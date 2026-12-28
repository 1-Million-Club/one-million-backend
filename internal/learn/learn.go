// Package learn is the catalogue of videos and materials (DB-38). Members
// read it; the `onemc learn` command manages it.
package learn

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
)

const (
	kindLink = "link"
	kindFile = "file"
	linkTTL  = 5 * time.Minute
)

// ErrNotFound covers items that don't exist, are hidden, or aren't for this member.
var ErrNotFound = httpx.NewError(http.StatusNotFound, "not_found", "We couldn't find that video")

// ErrStorageUnavailable means no bucket is set up.
var ErrStorageUnavailable = httpx.NewError(http.StatusServiceUnavailable, "storage_unavailable", "Files aren't available right now")

// Item is one video.
type Item struct {
	ID, Category, Title    string
	Presenter, Description *string
	YouTubeID              string
	DurationSeconds        int
	PublishedAt            time.Time
}

// Material goes with a video.
type Material struct {
	ID, Title, Kind string
	URL             string
	ExpiresAt       time.Time // files only: when the link stops working
	MimeType        *string   // files only
	SizeBytes       *int      // files only
	CreatedAt       time.Time
}

// Service reads and manages the catalogue. Store may be nil when R2 isn't
// set up: everything but files still works.
type Service struct {
	db    *pgxpool.Pool
	store storage.Store
	now   func() time.Time
}

// NewService builds a Service. A nil now means the real clock.
func NewService(db *pgxpool.Pool, store storage.Store, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{db: db, store: store, now: now}
}

// visible selects what a member ($1) may see in a year ($2): published items
// for everyone or for that year's cohort, and only if they're active in it.
const visible = `
	SELECT i.id, i.category, i.title, i.presenter, i.description, i.youtube_id, i.duration_seconds, i.published_at
	FROM learn_item i
	JOIN cohort c ON c.year = $2
	JOIN membership_period p ON p.cohort_id = c.id AND p.member_id = $1 AND p.status = 'active'
	WHERE i.published_at IS NOT NULL AND (i.cohort_id IS NULL OR i.cohort_id = c.id)`

func (s *Service) year() int { return s.now().In(members.Accra).Year() }

// List returns the videos a member can watch. Lapsed members get none.
func (s *Service) List(ctx context.Context, memberID string) ([]Item, error) {
	rows, err := s.db.Query(ctx, visible+` ORDER BY i.category, i.position, i.id`, memberID, s.year())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Item])
}

// Get returns one video with its materials. Files come as short-lived links.
func (s *Service) Get(ctx context.Context, memberID, id string) (Item, []Material, error) {
	rows, err := s.db.Query(ctx, visible+` AND i.id = $3`, memberID, s.year(), id)
	if err != nil {
		return Item{}, nil, err
	}
	item, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[Item])
	if errors.Is(err, pgx.ErrNoRows) {
		return Item{}, nil, ErrNotFound
	}
	if err != nil {
		return Item{}, nil, err
	}

	rows, err = s.db.Query(ctx,
		`SELECT id, title, kind, coalesce(url, object_key), mime_type, size_bytes, created_at FROM learn_material WHERE learn_item_id = $1 ORDER BY position, id`, id)
	if err != nil {
		return Item{}, nil, err
	}
	materials, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Material, error) {
		var m Material
		return m, r.Scan(&m.ID, &m.Title, &m.Kind, &m.URL, &m.MimeType, &m.SizeBytes, &m.CreatedAt)
	})
	if err != nil {
		return Item{}, nil, err
	}
	for i := range materials {
		m := &materials[i]
		if m.Kind != kindFile {
			continue
		}
		if s.store == nil {
			return Item{}, nil, ErrStorageUnavailable
		}
		link, err := s.store.PresignGet(ctx, m.URL, linkTTL)
		if err != nil {
			return Item{}, nil, err
		}
		m.URL, m.ExpiresAt = link.URL, link.ExpiresAt
	}
	return item, materials, nil
}
