package learn

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const maxFileBytes = 20 << 20

// Files the app can open, by what's in them, not their name.
var fileTypes = map[string]bool{"application/pdf": true, "image/jpeg": true, "image/png": true}

var youtubeID = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

var (
	errNoItem     = errors.New("there's no item with that id")
	errNoMaterial = errors.New("there's no material with that id")
)

// Change is what to set on an item. Nil fields stay as they are.
type Change struct {
	Category, Title, Presenter, Description *string
	Video                                   *string // a YouTube link or id
	Duration                                *time.Duration
	Year                                    *int // 0 means every active member
	Position                                *int
}

// ParseVideo pulls the id out of a YouTube link, or accepts a bare id.
func ParseVideo(s string) (string, error) {
	s = strings.TrimSpace(s)
	if youtubeID.MatchString(s) {
		return s, nil
	}
	if u, err := url.Parse(s); err == nil {
		id := u.Query().Get("v")
		switch strings.TrimPrefix(strings.TrimPrefix(u.Hostname(), "www."), "m.") {
		case "youtu.be":
			id = strings.Trim(u.Path, "/")
		case "youtube.com":
			if id == "" {
				id = u.Path[strings.LastIndex(u.Path, "/")+1:] // /embed/ID, /live/ID, /shorts/ID
			}
		default:
			id = ""
		}
		if youtubeID.MatchString(id) {
			return id, nil
		}
	}
	return "", errors.New("that isn't a YouTube link or video id")
}

// Add creates a hidden item at the end of its category. Category, Title,
// Video and Duration are required.
func (s *Service) Add(ctx context.Context, c Change) (string, error) {
	if c.Category == nil || c.Title == nil || c.Video == nil || c.Duration == nil {
		return "", errors.New("an item needs a category, title, video and duration")
	}
	video, err := ParseVideo(*c.Video)
	if err != nil {
		return "", err
	}
	category := strings.TrimSpace(*c.Category)
	var id string
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`INSERT INTO learn_item (category, title, youtube_id, duration_seconds, position)
			 VALUES ($1, $2, $3, $4, (SELECT coalesce(max(position), 0) + 1 FROM learn_item WHERE category = $1)) RETURNING id`,
			category, strings.TrimSpace(*c.Title), video, int(c.Duration.Seconds())).Scan(&id); err != nil {
			return explain(err)
		}
		return edit(ctx, tx, id, Change{Presenter: c.Presenter, Description: c.Description, Year: c.Year, Position: c.Position})
	})
	return id, err
}

// Edit changes an item.
func (s *Service) Edit(ctx context.Context, id string, c Change) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return edit(ctx, tx, id, c) })
}

func edit(ctx context.Context, tx pgx.Tx, id string, c Change) error {
	if c.Video != nil {
		video, err := ParseVideo(*c.Video)
		if err != nil {
			return err
		}
		c.Video = &video
	}
	var seconds *int
	if c.Duration != nil {
		n := int(c.Duration.Seconds())
		seconds = &n
	}
	for _, p := range []*string{c.Category, c.Title, c.Presenter, c.Description} {
		if p != nil {
			*p = strings.TrimSpace(*p)
		}
	}
	tag, err := tx.Exec(ctx,
		`UPDATE learn_item SET category = coalesce($2, category), title = coalesce($3, title),
		        presenter = CASE WHEN $4::text IS NULL THEN presenter ELSE nullif($4, '') END,
		        description = CASE WHEN $5::text IS NULL THEN description ELSE nullif($5, '') END,
		        youtube_id = coalesce($6, youtube_id), duration_seconds = coalesce($7, duration_seconds),
		        position = coalesce($8, position)
		 WHERE id = $1`, id, c.Category, c.Title, c.Presenter, c.Description, c.Video, seconds, c.Position)
	if err != nil {
		return explain(err)
	}
	if tag.RowsAffected() == 0 {
		return errNoItem
	}
	if c.Year == nil {
		return nil
	}
	if *c.Year == 0 {
		_, err = tx.Exec(ctx, `UPDATE learn_item SET cohort_id = NULL WHERE id = $1`, id)
		return err
	}
	tag, err = tx.Exec(ctx, `UPDATE learn_item i SET cohort_id = c.id FROM cohort c WHERE i.id = $1 AND c.year = $2`, id, *c.Year)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("there's no %d cohort yet; import its members first", *c.Year)
	}
	return err
}

// explain turns a failed check into something the operator can act on.
func explain(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == "22P02":
		return errors.New("that isn't a valid id")
	case pg.ConstraintName == "learn_item_duration_check":
		return errors.New("the duration must be more than zero")
	case pg.ConstraintName == "learn_item_category_check", pg.ConstraintName == "learn_item_title_check", pg.ConstraintName == "learn_material_title_check":
		return errors.New("a title or category can't be blank")
	}
	return err
}

// Publish shows an item to members, or hides it.
func (s *Service) Publish(ctx context.Context, id string, show bool) error {
	tag, err := s.db.Exec(ctx,
		`UPDATE learn_item SET published_at = CASE WHEN $2 THEN coalesce(published_at, $3) END WHERE id = $1`, id, show, s.now())
	if err != nil {
		return explain(err)
	}
	if tag.RowsAffected() == 0 {
		return errNoItem
	}
	return nil
}

const insertMaterial = `
	INSERT INTO learn_material (id, learn_item_id, title, kind, url, object_key, mime_type, size_bytes, position)
	SELECT $1, i.id, $3, $4, nullif($5, ''), nullif($6, ''), nullif($7, ''), nullif($8, 0),
	       (SELECT coalesce(max(position), 0) + 1 FROM learn_material WHERE learn_item_id = i.id)
	FROM learn_item i WHERE i.id = $2`

// file is what's stored in the bucket. Links leave it empty.
type file struct {
	key, mimeType string
	size          int
}

func (s *Service) attach(ctx context.Context, id, itemID, title, kind, link string, f file) error {
	tag, err := s.db.Exec(ctx, insertMaterial, id, itemID, strings.TrimSpace(title), kind, link, f.key, f.mimeType, f.size)
	if err != nil {
		return explain(err)
	}
	if tag.RowsAffected() == 0 {
		return errNoItem
	}
	return nil
}

// AttachLink adds a web link to an item.
func (s *Service) AttachLink(ctx context.Context, itemID, title, link string) (string, error) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("a link must start with https://")
	}
	id := uuid.NewString()
	return id, s.attach(ctx, id, itemID, title, kindLink, link, file{})
}

// AttachFile uploads a file and adds it to an item.
func (s *Service) AttachFile(ctx context.Context, itemID, title string, data []byte) (string, error) {
	if s.store == nil {
		return "", errors.New("R2 isn't set up (R2_ACCOUNT_ID is empty)")
	}
	if len(data) > maxFileBytes {
		return "", errors.New("the file is over 20 MB")
	}
	contentType := http.DetectContentType(data)
	if !fileTypes[contentType] {
		return "", errors.New("only PDF, JPEG and PNG files work")
	}
	id := uuid.NewString()
	key := "learn/" + id
	if err := s.store.Save(ctx, key, contentType, data); err != nil {
		return "", err
	}
	if err := s.attach(ctx, id, itemID, title, kindFile, "", file{key: key, mimeType: contentType, size: len(data)}); err != nil {
		return "", errors.Join(err, s.store.Delete(ctx, key))
	}
	return id, nil
}

// Detach removes a material, and its file. If the bucket fails, the row
// stays so it can be tried again.
func (s *Service) Detach(ctx context.Context, id string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var key *string
		err := tx.QueryRow(ctx, `DELETE FROM learn_material WHERE id = $1 RETURNING object_key`, id).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoMaterial
		}
		if err != nil || key == nil {
			return explain(err)
		}
		if s.store == nil {
			return errors.New("R2 isn't set up (R2_ACCOUNT_ID is empty)")
		}
		return s.store.Delete(ctx, *key)
	})
}

// Row is one line of the operator's list: an item, or one of its materials.
type Row struct {
	ID, Category, Title string
	Position            int
	Year                *int
	Published           bool
	Material            string // "link" or "file"; empty for an item
}

// All lists everything, hidden items included.
func (s *Service) All(ctx context.Context) ([]Row, error) {
	rows, err := s.db.Query(ctx,
		`SELECT id, category, title, position, year, published, material FROM (
		   SELECT i.id, i.category, i.title, i.position, c.year, i.published_at IS NOT NULL AS published, '' AS material,
		          i.position AS item_position, i.id AS item_id, 0 AS n
		   FROM learn_item i LEFT JOIN cohort c ON c.id = i.cohort_id
		   UNION ALL
		   SELECT m.id, i.category, m.title, m.position, c.year, i.published_at IS NOT NULL, m.kind, i.position, i.id, m.position
		   FROM learn_material m JOIN learn_item i ON i.id = m.learn_item_id LEFT JOIN cohort c ON c.id = i.cohort_id
		 ) x ORDER BY category, item_position, item_id, n`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Row])
}
