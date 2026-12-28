package contributions_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

var today = time.Date(2027, 3, 15, 0, 0, 0, 0, time.UTC)

type harness struct {
	svc   *contributions.Service
	pool  *pgxpool.Pool
	store *storage.Fake
	pdfs  *[]string
}

func setup(t *testing.T) harness {
	t.Helper()
	pool := testdb.New(t)
	store := &storage.Fake{}
	var extracted []string
	now := func() time.Time { return today.Add(10 * time.Hour) }
	inbox, err := notify.NewService(notify.Options{DB: pool, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	svc := contributions.NewService(contributions.Options{
		DB: pool, Store: store, Notify: inbox, Now: now,
		PDFText: func(_ context.Context, r io.Reader) (string, error) {
			b, _ := io.ReadAll(r)
			extracted = append(extracted, string(b))
			return "text of " + string(b), nil
		},
	})
	return harness{svc: svc, pool: pool, store: store, pdfs: &extracted}
}

var seq int

func (h harness) member(t *testing.T) string {
	t.Helper()
	seq++
	var id string
	if err := h.pool.QueryRow(context.Background(),
		`INSERT INTO member (name, phone, username, intake_year) VALUES ('Test Member', $1, $2, 2027) RETURNING id`,
		fmt.Sprintf("+23324%07d", seq), fmt.Sprintf("Steady Kente %d", seq)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// upload asks for a link and "uploads" the bytes to the fake bucket.
func (h harness) upload(t *testing.T, member string, data []byte, mime string) string {
	t.Helper()
	sum := sha256.Sum256(data)
	u, err := h.svc.CreateUpload(t.Context(), member, mime, int64(len(data)), sum[:])
	if err != nil {
		t.Fatalf("CreateUpload: %v", err)
	}
	h.store.Put("evidence/"+u.EvidenceID, data)
	return u.EvidenceID
}

func fields(amount int64, day int) contributions.Fields {
	return contributions.Fields{Type: "savings", AmountMinor: amount, Date: time.Date(2027, 3, day, 0, 0, 0, 0, time.UTC),
		Institution: "Databank", Reference: ""}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *httpx.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("got error %v, want code %s", err, code)
	}
}

func (h harness) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := h.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (h harness) reject(t *testing.T, contributionID string) {
	t.Helper()
	var admin string
	if err := h.pool.QueryRow(context.Background(),
		`INSERT INTO admin_user (email, name) VALUES ($1, 'Test Reviewer') RETURNING id`,
		fmt.Sprintf("reviewer%d@example.com", seq)).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	seq++
	if _, err := h.pool.Exec(context.Background(),
		`UPDATE review SET decision = 'rejected', decided_at = now(), decided_by_admin_id = $2,
		        reason_code = 'unreadable', reason_label = 'We couldn''t read the image'
		 WHERE contribution_id = $1 AND decided_at IS NULL`, contributionID, admin); err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(context.Background(), `UPDATE contribution SET status = 'rejected' WHERE id = $1`, contributionID); err != nil {
		t.Fatal(err)
	}
}

func TestEvidence(t *testing.T) {
	h := setup(t)
	alice, bob := h.member(t), h.member(t)

	t.Run("the same file twice is refused", func(t *testing.T) {
		data := []byte("receipt one")
		id := h.upload(t, alice, data, "image/jpeg")
		if _, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(150000, 3), EvidenceIDs: []string{id}}); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		_, err := h.svc.CreateUpload(t.Context(), alice, "image/jpeg", int64(len(data)), sum[:])
		wantCode(t, err, "duplicate_file")
		// Another member may upload identical bytes.
		if _, err := h.svc.CreateUpload(t.Context(), bob, "image/jpeg", int64(len(data)), sum[:]); err != nil {
			t.Errorf("bob's upload: %v", err)
		}
	})

	t.Run("an unfinished upload of the same file gets the same id again", func(t *testing.T) {
		data := []byte("never uploaded")
		sum := sha256.Sum256(data)
		a, err := h.svc.CreateUpload(t.Context(), alice, "image/png", int64(len(data)), sum[:])
		if err != nil {
			t.Fatal(err)
		}
		b, err := h.svc.CreateUpload(t.Context(), alice, "image/png", int64(len(data)), sum[:])
		if err != nil || b.EvidenceID != a.EvidenceID {
			t.Errorf("second link: %v, %s vs %s", err, b.EvidenceID, a.EvidenceID)
		}
	})

	t.Run("a file that never reached the bucket can't be attached", func(t *testing.T) {
		sum := sha256.Sum256([]byte("missing"))
		u, err := h.svc.CreateUpload(t.Context(), alice, "image/jpeg", 7, sum[:])
		if err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(1000, 1), EvidenceIDs: []string{u.EvidenceID}})
		wantCode(t, err, "evidence_not_uploaded")
	})

	t.Run("a stored file that isn't the declared one is refused", func(t *testing.T) {
		declared := []byte("declared bytes")
		sum := sha256.Sum256(declared)
		u, err := h.svc.CreateUpload(t.Context(), alice, "image/jpeg", int64(len(declared)), sum[:])
		if err != nil {
			t.Fatal(err)
		}
		h.store.Put("evidence/"+u.EvidenceID, []byte("swapped bytes!"))
		_, err = h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(1000, 1), EvidenceIDs: []string{u.EvidenceID}})
		wantCode(t, err, "evidence_mismatch")
	})

	t.Run("another member's file is not found", func(t *testing.T) {
		bobs := h.upload(t, bob, []byte("bob's receipt"), "image/jpeg")
		_, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(1000, 1), EvidenceIDs: []string{bobs}})
		wantCode(t, err, "not_found")
		_, err = h.svc.ViewURL(t.Context(), alice, bobs)
		wantCode(t, err, "not_found")
	})

	t.Run("a PDF's text is stored, and the phone's OCR text too", func(t *testing.T) {
		id := h.upload(t, alice, []byte("%PDF statement"), "application/pdf")
		if _, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{
			Fields: fields(2000, 2), EvidenceIDs: []string{id}, DeviceOCR: "GHS 20.00",
		}); err != nil {
			t.Fatal(err)
		}
		if n := h.count(t, `SELECT count(*) FROM evidence WHERE id = $1 AND pdf_text = 'text of %PDF statement' AND device_ocr_text = 'GHS 20.00'`, id); n != 1 {
			t.Error("texts not stored")
		}
		if _, err := h.svc.ViewURL(t.Context(), alice, id); err != nil {
			t.Errorf("view link: %v", err)
		}
	})
}

func TestCreate(t *testing.T) {
	h := setup(t)
	alice := h.member(t)

	t.Run("without proof it's recorded and never reaches review", func(t *testing.T) {
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(50000, 10)})
		if err != nil {
			t.Fatal(err)
		}
		if c.Status != "recorded" || len(c.Evidence) != 0 {
			t.Errorf("got %+v", c)
		}
		if n := h.count(t, `SELECT count(*) FROM review WHERE contribution_id = $1`, c.ID); n != 0 {
			t.Error("a recorded entry opened a review round")
		}
		if n := h.count(t, `SELECT count(*) FROM contribution_revision WHERE contribution_id = $1 AND kind = 'recorded'`, c.ID); n != 1 {
			t.Error("no recorded revision")
		}
	})

	t.Run("with proof it's pending in review round 1", func(t *testing.T) {
		id := h.upload(t, alice, []byte("proof for pending"), "image/jpeg")
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(60000, 11), EvidenceIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		if c.Status != "pending" || len(c.Evidence) != 1 || !c.Evidence[0].Available ||
			c.Evidence[0].SizeBytes != len("proof for pending") {
			t.Errorf("got %+v", c)
		}
		if n := h.count(t, `SELECT count(*) FROM review WHERE contribution_id = $1 AND round = 1 AND decided_at IS NULL`, c.ID); n != 1 {
			t.Error("no open round 1")
		}
	})

	t.Run("a future date and a zero amount are refused", func(t *testing.T) {
		f := fields(0, 16)
		_, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: f})
		wantCode(t, err, "validation_failed")
	})

	t.Run("an Idempotency-Key replays; a reused key with another body is refused", func(t *testing.T) {
		key := uuid.New()
		first, err := h.svc.Create(t.Context(), alice, &key, contributions.Submission{Fields: fields(70000, 12)})
		if err != nil {
			t.Fatal(err)
		}
		again, err := h.svc.Create(t.Context(), alice, &key, contributions.Submission{Fields: fields(70000, 12)})
		if err != nil || again.ID != first.ID {
			t.Fatalf("replay: %v, %s vs %s", err, again.ID, first.ID)
		}
		if n := h.count(t, `SELECT count(*) FROM contribution WHERE member_id = $1 AND amount_minor = 70000`, alice); n != 1 {
			t.Errorf("%d entries, want 1", n)
		}
		_, err = h.svc.Create(t.Context(), alice, &key, contributions.Submission{Fields: fields(71000, 12)})
		wantCode(t, err, "idempotency_key_reused")
	})

	t.Run("a near-duplicate is flagged", func(t *testing.T) {
		bob := h.member(t)
		first := h.upload(t, bob, []byte("first receipt"), "image/jpeg")
		a, err := h.svc.Create(t.Context(), bob, nil, contributions.Submission{Fields: fields(88800, 5), EvidenceIDs: []string{first}})
		if err != nil {
			t.Fatal(err)
		}
		second := h.upload(t, bob, []byte("second receipt"), "image/jpeg")
		f := fields(88800, 7) // same amount, two days later
		f.Reference = "TX 123"
		b, err := h.svc.Create(t.Context(), bob, nil, contributions.Submission{Fields: f, EvidenceIDs: []string{second}})
		if err != nil {
			t.Fatal(err)
		}
		if n := h.count(t, `SELECT count(*) FROM duplicate_flag WHERE contribution_id = $1 AND resembles_contribution_id = $2
		                    AND match_kind = 'same_amount_near_date'`, b.ID, a.ID); n != 1 {
			t.Error("same amount within 3 days not flagged")
		}

		third := h.upload(t, bob, []byte("third receipt"), "image/jpeg")
		g := fields(10, 1) // different amount, far away, same reference
		g.Reference = "tx123"
		c, err := h.svc.Create(t.Context(), bob, nil, contributions.Submission{Fields: g, EvidenceIDs: []string{third}})
		if err != nil {
			t.Fatal(err)
		}
		if n := h.count(t, `SELECT count(*) FROM duplicate_flag WHERE contribution_id = $1 AND match_kind = 'same_reference'`, c.ID); n != 1 {
			t.Error("same reference not flagged")
		}
	})
}

func TestChanges(t *testing.T) {
	h := setup(t)
	alice := h.member(t)

	t.Run("a recorded entry can be edited, and the change is logged", func(t *testing.T) {
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(1000, 1)})
		if err != nil {
			t.Fatal(err)
		}
		amount, note := int64(1500), "corrected"
		got, err := h.svc.Edit(t.Context(), alice, c.ID, contributions.Update{AmountMinor: &amount, Note: &note})
		if err != nil {
			t.Fatal(err)
		}
		if got.AmountMinor != 1500 || got.Note != "corrected" || got.Status != "recorded" {
			t.Errorf("got %+v", got)
		}
		if n := h.count(t, `SELECT count(*) FROM contribution_revision WHERE contribution_id = $1 AND kind = 'edited'
		                    AND changes->'amountMinor' = '[1000, 1500]'::jsonb`, c.ID); n != 1 {
			t.Error("edit not logged with its change")
		}
	})

	t.Run("a pending entry can't be edited", func(t *testing.T) {
		id := h.upload(t, alice, []byte("pending proof"), "image/jpeg")
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(2000, 2), EvidenceIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		amount := int64(1)
		_, err = h.svc.Edit(t.Context(), alice, c.ID, contributions.Update{AmountMinor: &amount})
		wantCode(t, err, "invalid_state")
	})

	t.Run("attaching proof to a recorded entry opens round 1", func(t *testing.T) {
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(3000, 3)})
		if err != nil {
			t.Fatal(err)
		}
		id := h.upload(t, alice, []byte("late proof"), "image/png")
		got, err := h.svc.AttachEvidence(t.Context(), alice, c.ID, []string{id}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "pending" || len(got.Evidence) != 1 {
			t.Errorf("got %+v", got)
		}
		if n := h.count(t, `SELECT count(*) FROM contribution_revision WHERE contribution_id = $1 AND kind = 'proof_attached' AND review_id IS NOT NULL`, c.ID); n != 1 {
			t.Error("proof_attached not logged")
		}
		_, err = h.svc.AttachEvidence(t.Context(), alice, c.ID, []string{id}, "")
		wantCode(t, err, "invalid_state")
	})

	t.Run("resubmitting a rejected entry opens round 2 and shows the old reason until then", func(t *testing.T) {
		id := h.upload(t, alice, []byte("blurry"), "image/jpeg")
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(4000, 4), EvidenceIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		h.reject(t, c.ID)
		got, err := h.svc.Get(t.Context(), alice, c.ID)
		if err != nil || got.Rejection == nil || got.Rejection.Code != "unreadable" {
			t.Fatalf("rejected entry: %+v %v", got, err)
		}

		sharp := h.upload(t, alice, []byte("sharp"), "image/jpeg")
		got, err = h.svc.Resubmit(t.Context(), alice, c.ID, contributions.Submission{Fields: fields(4100, 4), EvidenceIDs: []string{sharp}})
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "pending" || got.AmountMinor != 4100 || got.Rejection != nil || len(got.Evidence) != 1 || got.Evidence[0].ID != sharp {
			t.Errorf("got %+v", got)
		}
		if n := h.count(t, `SELECT count(*) FROM review WHERE contribution_id = $1 AND round = 2 AND submitted_amount_minor = 4100`, c.ID); n != 1 {
			t.Error("no round 2 with the new amount")
		}
		if n := h.count(t, `SELECT count(*) FROM contribution_evidence_link WHERE contribution_id = $1 AND NOT is_current`, c.ID); n != 1 {
			t.Error("the old file wasn't kept as history")
		}
	})

	t.Run("resubmitting without proof needs the old files to still exist", func(t *testing.T) {
		id := h.upload(t, alice, []byte("gone later"), "image/jpeg")
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(5000, 5), EvidenceIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		h.reject(t, c.ID)
		if _, err := h.pool.Exec(context.Background(),
			`UPDATE evidence SET object_key = NULL, device_ocr_text = NULL, pdf_text = NULL, deleted_at = now() WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.Resubmit(t.Context(), alice, c.ID, contributions.Submission{Fields: fields(5000, 5)})
		wantCode(t, err, "evidence_required")
	})

	t.Run("a withdrawn entry leaves every count and closes its round", func(t *testing.T) {
		bob := h.member(t)
		id := h.upload(t, bob, []byte("to withdraw"), "image/jpeg")
		c, err := h.svc.Create(t.Context(), bob, nil, contributions.Submission{Fields: fields(9900, 9), EvidenceIDs: []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		counted := `SELECT coalesce(sum(counted_minor), 0) FROM reporting.monthly_totals t JOIN member m ON m.code = t.member_code WHERE m.id = $1`
		if n := h.count(t, counted, bob); n != 9900 {
			t.Fatalf("counted before = %d", n)
		}
		got, err := h.svc.Withdraw(t.Context(), bob, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "withdrawn" {
			t.Errorf("status %s", got.Status)
		}
		if n := h.count(t, counted, bob); n != 0 {
			t.Errorf("counted after = %d", n)
		}
		if n := h.count(t, `SELECT count(*) FROM review WHERE contribution_id = $1 AND closed_by_withdrawal_at IS NOT NULL`, c.ID); n != 1 {
			t.Error("round not closed")
		}
		if n := h.count(t, `SELECT count(*) FROM contribution WHERE id = $1 AND delete_after = '2027-04-14'`, c.ID); n != 1 {
			t.Error("delete_after not 30 days out")
		}
		_, err = h.svc.Withdraw(t.Context(), bob, c.ID)
		wantCode(t, err, "invalid_state")
	})

	t.Run("another member's entry is not found", func(t *testing.T) {
		c, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: fields(6000, 6)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.Withdraw(t.Context(), h.member(t), c.ID)
		wantCode(t, err, "not_found")
	})
}

func TestListAndSuggestions(t *testing.T) {
	h := setup(t)
	alice := h.member(t)
	for i, amt := range []int64{500, 300, 900, 100, 700} {
		f := fields(amt, i+1)
		if i%2 == 1 {
			f.Type = "investment"
			f.Institution = "My Own Broker"
		}
		if _, err := h.svc.Create(t.Context(), alice, nil, contributions.Submission{Fields: f}); err != nil {
			t.Fatal(err)
		}
	}

	collect := func(t *testing.T, f contributions.Filter) []int64 {
		t.Helper()
		var out []int64
		for range 10 {
			p, err := h.svc.List(t.Context(), alice, f)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range p.Items {
				out = append(out, c.AmountMinor)
			}
			if p.NextCursor == "" {
				return out
			}
			f.Cursor = p.NextCursor
		}
		t.Fatal("too many pages")
		return nil
	}

	t.Run("newest first, two at a time", func(t *testing.T) {
		got := collect(t, contributions.Filter{Limit: 2})
		if fmt.Sprint(got) != "[700 100 900 300 500]" {
			t.Errorf("got %v", got)
		}
	})

	t.Run("by amount, largest first", func(t *testing.T) {
		got := collect(t, contributions.Filter{Sort: "amount_desc", Limit: 2})
		if fmt.Sprint(got) != "[900 700 500 300 100]" {
			t.Errorf("got %v", got)
		}
	})

	t.Run("filtered by type and date", func(t *testing.T) {
		got := collect(t, contributions.Filter{Type: "investment"})
		if fmt.Sprint(got) != "[100 300]" {
			t.Errorf("type: %v", got)
		}
		got = collect(t, contributions.Filter{From: time.Date(2027, 3, 2, 0, 0, 0, 0, time.UTC), To: time.Date(2027, 3, 3, 0, 0, 0, 0, time.UTC)})
		if fmt.Sprint(got) != "[900 300]" {
			t.Errorf("dates: %v", got)
		}
	})

	t.Run("a cursor from another sort is refused", func(t *testing.T) {
		p, err := h.svc.List(t.Context(), alice, contributions.Filter{Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.List(t.Context(), alice, contributions.Filter{Limit: 1, Sort: "amount_asc", Cursor: p.NextCursor})
		wantCode(t, err, "validation_failed")
	})

	t.Run("suggestions put the member's own institutions first", func(t *testing.T) {
		got, err := h.svc.Institutions(t.Context(), alice, "")
		if err != nil {
			t.Fatal(err)
		}
		// The fixed clock gives both of her institutions the same time, so either order is fine.
		if len(got) != 10 || !slices.Contains(got[:2], "My Own Broker") || !slices.Contains(got[:2], "Databank") ||
			slices.Contains(got[2:], "Databank") {
			t.Errorf("got %v", got)
		}
		got, err = h.svc.Institutions(t.Context(), alice, "stanbic")
		if err != nil || len(got) != 1 || !strings.Contains(got[0], "Stanbic") {
			t.Errorf("search: %v %v", got, err)
		}
		got, err = h.svc.Institutions(t.Context(), alice, "%")
		if err != nil || len(got) != 0 {
			t.Errorf("a %% search matched %v", got)
		}
	})
}
