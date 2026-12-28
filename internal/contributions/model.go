// Package contributions records members' contributions and their proof
// (DB-13 to DB-19, DB-29, DB-30).
package contributions

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/leaderboard"
	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
)

// Statuses (DB-15, DB-30).
const (
	statusRecorded  = "recorded"
	statusPending   = "pending"
	statusApproved  = "approved"
	statusRejected  = "rejected"
	statusWithdrawn = "withdrawn"
	statusVoided    = "voided"
)

// codeOutOfRange is the field error for a value outside its allowed range.
const codeOutOfRange = "out_of_range"

// codeNotAllowed is the field error for a value outside a fixed list.
const codeNotAllowed = "not_allowed"

// Limits.
const (
	maxAmountMinor = 100_000_000_000 // GHS 1,000,000,000: anything above is a typo
	linkTTL        = 5 * time.Minute
	maxFileBytes   = 10 << 20
	duplicateDays  = 3
)

var earliestDate = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// Errors returned to the app. Codes match api/app.yaml.
var (
	ErrNotFound            = httpx.NewError(http.StatusNotFound, "not_found", "Not found")
	ErrInvalidState        = httpx.NewError(http.StatusConflict, "invalid_state", "This contribution can't do that in its current state")
	ErrDuplicateFile       = httpx.NewError(http.StatusConflict, "duplicate_file", "You've uploaded this file before")
	ErrEvidenceNotUploaded = httpx.NewError(http.StatusUnprocessableEntity, "evidence_not_uploaded", "A proof file hasn't finished uploading")
	ErrEvidenceRequired    = httpx.NewError(http.StatusUnprocessableEntity, "evidence_required", "Attach proof before sending this back")
	ErrIdempotencyReused   = httpx.NewError(http.StatusUnprocessableEntity, "idempotency_key_reused", "That Idempotency-Key was used for a different request")
	ErrInProgress          = httpx.NewError(http.StatusConflict, "in_progress", "The same request is still being handled; try again shortly")
	ErrStorageUnavailable  = httpx.NewError(http.StatusServiceUnavailable, "storage_unavailable", "File storage isn't set up")
)

// Fields are what a member enters for a contribution.
type Fields struct {
	Type        string // savings or investment
	AmountMinor int64
	Date        time.Time
	Institution string
	Reference   string
	Note        string
}

// Evidence is one proof file as the app sees it.
type Evidence struct {
	ID        string
	MimeType  string
	SizeBytes int
	Available bool
}

// Rejection is the reviewer's reason, on rejected entries.
type Rejection struct {
	Code, Label, Note string
	RejectedAt        time.Time
}

// ReviewerFix is a typo a reviewer fixed before approving.
type ReviewerFix struct {
	Fields []string
	Reason string
}

// Contribution is one entry as the app sees it.
type Contribution struct {
	ID              string
	Type            string
	AmountMinor     int64
	Date            time.Time
	Institution     string
	Reference       string
	Note            string
	Status          string
	Source          string
	CreatedAt       time.Time
	StatusChangedAt time.Time
	Evidence        []Evidence
	Rejection       *Rejection
	Fix             *ReviewerFix
	Impact          *leaderboard.Impact // from Get only, while the month is live
}

// PDFText turns a PDF into text for later extraction.
type PDFText func(ctx context.Context, pdf io.Reader) (string, error)

// Service records contributions.
type Service struct {
	db      *pgxpool.Pool
	store   storage.Store
	pdfText PDFText
	notify  *notify.Service
	boards  *leaderboard.Service
	now     func() time.Time
	log     *slog.Logger
}

// Options configures a Service. Store may be nil when R2 isn't set up:
// entries without proof still work.
type Options struct {
	DB      *pgxpool.Pool
	Store   storage.Store
	PDFText PDFText
	Notify  *notify.Service // nil tells members nothing; for tests
	Logger  *slog.Logger
	Now     func() time.Time
}

// NewService builds a Service.
func NewService(o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.PDFText == nil {
		o.PDFText = PDFToText
	}
	return &Service{db: o.DB, store: o.Store, pdfText: o.PDFText, notify: o.Notify, boards: leaderboard.NewService(o.DB, o.Now), now: o.Now, log: o.Logger}
}

func (s *Service) today() time.Time {
	t := s.now().In(members.Accra)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// clean trims the text fields and checks the rest. The spec has already
// checked lengths, the type enum and the currency.
func (s *Service) clean(f Fields) (Fields, error) {
	f.Institution = strings.TrimSpace(f.Institution)
	f.Reference = strings.TrimSpace(f.Reference)
	f.Note = strings.TrimSpace(f.Note)
	f.Date = time.Date(f.Date.Year(), f.Date.Month(), f.Date.Day(), 0, 0, 0, 0, time.UTC)

	var bad []httpx.FieldError
	if f.Type != "savings" && f.Type != "investment" {
		bad = append(bad, httpx.FieldError{Field: "type", Code: codeNotAllowed})
	}
	if f.AmountMinor <= 0 || f.AmountMinor > maxAmountMinor {
		bad = append(bad, httpx.FieldError{Field: "amount.amountMinor", Code: codeOutOfRange})
	}
	if f.Date.After(s.today()) || f.Date.Before(earliestDate) {
		bad = append(bad, httpx.FieldError{Field: "contributionDate", Code: codeOutOfRange})
	}
	if len(bad) > 0 {
		return Fields{}, httpx.Validation("Some fields need fixing", bad...)
	}
	return f, nil
}

// nullable turns "" into NULL for the database.
func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
