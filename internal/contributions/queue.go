package contributions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ReviewItem is an entry waiting for a reviewer.
type ReviewItem struct {
	Fields
	ContributionID string
	Round          int
	SubmittedAt    time.Time
	MemberCode     string
	MemberName     string
	IntakeLabel    string
	DeviceOCR      string
	Files          []ReviewFile
	Flags          []DuplicateFlag
	Previous       []PastRound // only from ReviewItem

	reviewID int64
}

// ReviewFile is one proof file on an item.
type ReviewFile struct {
	ID        string
	MimeType  string
	SizeBytes int
}

// DuplicateFlag points at another entry this one resembles, as it is now.
type DuplicateFlag struct {
	MatchKind      string
	ContributionID string
	Status         string
	AmountMinor    int64
	Date           time.Time
}

// PastRound is an earlier, closed round of the same entry.
type PastRound struct {
	Round       int
	SubmittedAt time.Time
	Decision    string
	ReasonCode  string
	Note        string
	DecidedBy   string
	DecidedAt   *time.Time
}

// QueuePage is one page of the review queue.
type QueuePage struct {
	Items        []ReviewItem
	TotalWaiting int
	NextCursor   string
}

type queueCursor struct {
	At time.Time `json:"t"`
	ID int64     `json:"id"`
}

// The open-round condition matches review_queue_idx.
const selectQueue = `SELECT r.id, r.contribution_id, r.round, r.submitted_at, c.type, c.amount_minor, c.contribution_date,
	c.institution, c.reference, c.note, m.code, m.name, m.intake_label
	FROM review r JOIN contribution c ON c.id = r.contribution_id JOIN member m ON m.id = c.member_id
	WHERE r.decided_at IS NULL AND r.closed_by_withdrawal_at IS NULL AND r.closed_by_void_at IS NULL`

func scanQueue(r pgx.CollectableRow) (ReviewItem, error) {
	var it ReviewItem
	var inst, ref, note, intake *string
	err := r.Scan(&it.reviewID, &it.ContributionID, &it.Round, &it.SubmittedAt, &it.Type, &it.AmountMinor, &it.Date,
		&inst, &ref, &note, &it.MemberCode, &it.MemberName, &intake)
	it.Institution, it.Reference, it.Note, it.IntakeLabel = deref(inst), deref(ref), deref(note), deref(intake)
	return it, err
}

// Queue lists entries waiting for review, oldest first.
func (s *Service) Queue(ctx context.Context, cursor string, limit int) (QueuePage, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	var after queueCursor // the zero time sorts before every round
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || json.Unmarshal(raw, &after) != nil || after.ID == 0 {
			return QueuePage{}, errBadCursor
		}
	}
	var page QueuePage
	if err := s.db.QueryRow(ctx,
		`SELECT count(*) FROM review
		 WHERE decided_at IS NULL AND closed_by_withdrawal_at IS NULL AND closed_by_void_at IS NULL`).Scan(&page.TotalWaiting); err != nil {
		return QueuePage{}, err
	}
	rows, err := s.db.Query(ctx,
		selectQueue+` AND (r.submitted_at, r.id) > ($1, $2) ORDER BY r.submitted_at, r.id LIMIT $3`, after.At, after.ID, limit+1)
	if err != nil {
		return QueuePage{}, err
	}
	items, err := pgx.CollectRows(rows, scanQueue)
	if err != nil {
		return QueuePage{}, err
	}
	if len(items) > limit {
		items = items[:limit]
		last := &items[limit-1]
		b, _ := json.Marshal(queueCursor{At: last.SubmittedAt, ID: last.reviewID})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(b)
	}
	if err := s.addProof(ctx, items); err != nil {
		return QueuePage{}, err
	}
	page.Items = items
	return page, nil
}

// QueueItem returns one waiting entry with its earlier rounds. An entry
// that's no longer waiting is not found.
func (s *Service) QueueItem(ctx context.Context, contributionID string) (ReviewItem, error) {
	rows, err := s.db.Query(ctx, selectQueue+` AND r.contribution_id = $1`, contributionID)
	if err != nil {
		return ReviewItem{}, err
	}
	it, err := pgx.CollectExactlyOneRow(rows, scanQueue)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReviewItem{}, ErrNotFound
	}
	if err != nil {
		return ReviewItem{}, err
	}
	items := []ReviewItem{it}
	if err := s.addProof(ctx, items); err != nil {
		return ReviewItem{}, err
	}
	rows, err = s.db.Query(ctx,
		`SELECT r.round, r.submitted_at, coalesce(r.decision, 'withdrawn'), r.reason_code, r.reason_note, a.name,
		        coalesce(r.decided_at, r.closed_by_withdrawal_at)
		 FROM review r LEFT JOIN admin_user a ON a.id = r.decided_by_admin_id
		 WHERE r.contribution_id = $1 AND r.round < $2 ORDER BY r.round DESC`, contributionID, it.Round)
	if err != nil {
		return ReviewItem{}, err
	}
	items[0].Previous, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PastRound, error) {
		var p PastRound
		var code, note, by *string
		err := r.Scan(&p.Round, &p.SubmittedAt, &p.Decision, &code, &note, &by, &p.DecidedAt)
		p.ReasonCode, p.Note, p.DecidedBy = deref(code), deref(note), deref(by)
		return p, err
	})
	return items[0], err
}

// addProof fills in files, OCR text and duplicate flags for a page of items.
func (s *Service) addProof(ctx context.Context, items []ReviewItem) error {
	contributionIDs, reviewIDs := make([]string, len(items)), make([]int64, len(items))
	byContribution, byReview := map[string]*ReviewItem{}, map[int64]*ReviewItem{}
	for i := range items {
		it := &items[i]
		contributionIDs[i], reviewIDs[i] = it.ContributionID, it.reviewID
		byContribution[it.ContributionID], byReview[it.reviewID] = it, it
	}

	rows, err := s.db.Query(ctx,
		`SELECT l.contribution_id, e.id, e.mime_type, e.size_bytes, e.device_ocr_text
		 FROM contribution_evidence_link l JOIN evidence e ON e.id = l.evidence_id
		 WHERE l.contribution_id = ANY($1::uuid[]) AND l.is_current AND e.deleted_at IS NULL
		 ORDER BY l.attached_at, e.id`, contributionIDs)
	if err != nil {
		return err
	}
	var (
		cid string
		f   ReviewFile
		ocr *string
	)
	if _, err := pgx.ForEachRow(rows, []any{&cid, &f.ID, &f.MimeType, &f.SizeBytes, &ocr}, func() error {
		it := byContribution[cid]
		it.Files = append(it.Files, f)
		if it.DeviceOCR == "" {
			it.DeviceOCR = deref(ocr)
		}
		return nil
	}); err != nil {
		return err
	}

	rows, err = s.db.Query(ctx,
		`SELECT f.review_id, f.match_kind, c.id, c.status, c.amount_minor, c.contribution_date
		 FROM duplicate_flag f JOIN contribution c ON c.id = f.resembles_contribution_id
		 WHERE f.review_id = ANY($1) ORDER BY f.id`, reviewIDs)
	if err != nil {
		return err
	}
	var (
		rid int64
		d   DuplicateFlag
	)
	_, err = pgx.ForEachRow(rows, []any{&rid, &d.MatchKind, &d.ContributionID, &d.Status, &d.AmountMinor, &d.Date}, func() error {
		byReview[rid].Flags = append(byReview[rid].Flags, d)
		return nil
	})
	return err
}
