package learn_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/learn"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

func TestParseVideo(t *testing.T) {
	const id = "dQw4w9WgXcQ"
	for _, ok := range []string{id, "https://youtu.be/" + id + "?t=10", "https://www.youtube.com/watch?v=" + id + "&list=x",
		"https://m.youtube.com/watch?v=" + id, "https://youtube.com/embed/" + id, "https://www.youtube.com/live/" + id} {
		if got, err := learn.ParseVideo(ok); err != nil || got != id {
			t.Errorf("%s: %q, %v", ok, got, err)
		}
	}
	for _, bad := range []string{"", "short", "https://vimeo.com/watch?v=" + id, "https://youtube.com/", "https://youtube.com/watch?v=no"} {
		if got, err := learn.ParseVideo(bad); err == nil {
			t.Errorf("%q was read as %q", bad, got)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func TestLearn(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	store := &storage.Fake{}
	svc := learn.NewService(pool, store, func() time.Time { return time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC) })
	member := func(n, year int) (id string) {
		if err := pool.QueryRow(ctx,
			`INSERT INTO member (name, phone, username, intake_year) VALUES ('Test Member', $1, $2, 2026) RETURNING id`,
			fmt.Sprintf("+23324000000%d", n), fmt.Sprintf("Steady Kente %d", n)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{
			`INSERT INTO cohort (year, name, starts_on) SELECT $2::int, $2::int::text, make_date($2::int, 1, 1) WHERE $1::uuid IS NOT NULL ON CONFLICT DO NOTHING`,
			`INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM cohort WHERE year = $2`,
		} {
			if _, err := pool.Exec(ctx, sql, id, year); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	active, lapsed := member(1, 2027), member(2, 2026)

	add := func(title string, year int) string {
		c := learn.Change{Category: ptr("Basics"), Title: &title, Video: ptr("https://youtu.be/dQw4w9WgXcQ"), Duration: ptr(90 * time.Second)}
		if year != 0 {
			c.Year = &year
		}
		id, err := svc.Add(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	titles := func(m string) string {
		items, err := svc.List(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, 0, len(items))
		for i := range items {
			out = append(out, items[i].Title)
		}
		return strings.Join(out, ",")
	}
	everyone, ours, old, hidden := add("Everyone", 0), add("Ours", 2027), add("Old", 2026), add("Hidden", 0)
	if titles(active) != "" {
		t.Error("new items aren't hidden")
	}
	for _, id := range []string{everyone, ours, old} {
		if err := svc.Publish(ctx, id, true); err != nil {
			t.Fatal(err)
		}
	}
	if a, l := titles(active), titles(lapsed); a != "Everyone,Ours" || l != "" {
		t.Errorf("active sees %q, lapsed sees %q", a, l)
	}
	for m, id := range map[string]string{lapsed: everyone, active: hidden} {
		if _, _, err := svc.Get(ctx, m, id); !errors.Is(err, learn.ErrNotFound) {
			t.Errorf("got %v, want not found", err)
		}
	}

	if err := svc.Edit(ctx, ours, learn.Change{Title: ptr("First"), Position: ptr(0), Presenter: ptr("Ama")}); err != nil {
		t.Fatal(err)
	}
	if got := titles(active); got != "First,Everyone" {
		t.Errorf("after the edit: %q", got)
	}

	// Materials: a link, and a file that arrives as a short link.
	if _, err := svc.AttachLink(ctx, ours, "Slides", "https://example.com/slides"); err != nil {
		t.Fatal(err)
	}
	file, err := svc.AttachFile(ctx, ours, "Notes", []byte("%PDF-1.7 notes"))
	if err != nil {
		t.Fatal(err)
	}
	item, materials, err := svc.Get(ctx, active, ours)
	if err != nil || len(materials) != 2 || *item.Presenter != "Ama" || item.DurationSeconds != 90 {
		t.Fatalf("%+v %+v %v", item, materials, err)
	}
	if materials[0].URL != "https://example.com/slides" || !materials[0].ExpiresAt.IsZero() ||
		!strings.Contains(materials[1].URL, "learn/"+file) || materials[1].ExpiresAt.IsZero() {
		t.Errorf("materials %+v", materials)
	}
	if m := materials[0]; m.MimeType != nil || m.SizeBytes != nil || m.CreatedAt.IsZero() {
		t.Errorf("link details %+v", m)
	}
	if m := materials[1]; m.MimeType == nil || *m.MimeType != "application/pdf" || m.SizeBytes == nil || *m.SizeBytes != len("%PDF-1.7 notes") {
		t.Errorf("file details %+v", m)
	}
	if want := time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC); !item.PublishedAt.Equal(want) {
		t.Errorf("published %v", item.PublishedAt)
	}
	if rows, err := svc.All(ctx); err != nil || len(rows) != 6 || rows[0].Title != "First" || rows[2].Material != "file" {
		t.Errorf("list %+v, %v", rows, err)
	}
	if err := svc.Detach(ctx, file); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Head(ctx, "learn/"+file); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("the file is still in the bucket: %v", err)
	}

	missing := "01900000-0000-7000-8000-000000000000"
	for name, err := range map[string]error{
		"http link":       second(svc.AttachLink(ctx, ours, "x", "http://example.com")),
		"a program":       second(svc.AttachFile(ctx, ours, "x", []byte("MZ\x90\x00"))),
		"unknown item":    svc.Publish(ctx, missing, true),
		"not an id":       svc.Publish(ctx, "nope", true),
		"attach nowhere":  second(svc.AttachLink(ctx, missing, "x", "https://example.com")),
		"detach nothing":  svc.Detach(ctx, missing),
		"no such cohort":  svc.Edit(ctx, ours, learn.Change{Year: ptr(2050)}),
		"blank title":     svc.Edit(ctx, ours, learn.Change{Title: ptr(" ")}),
		"nothing to show": second(svc.Add(ctx, learn.Change{Title: ptr("x")})),
	} {
		if err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func second[T any](_ T, err error) error { return err }
