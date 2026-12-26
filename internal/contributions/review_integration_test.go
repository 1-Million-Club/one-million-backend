package contributions_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

func (h harness) reviewer(t *testing.T) string {
	t.Helper()
	seq++
	var id string
	if err := h.pool.QueryRow(context.Background(),
		`INSERT INTO admin_user (email, name) VALUES ($1, 'Test Reviewer') RETURNING id`,
		fmt.Sprintf("r%d@example.com", seq)).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (h harness) pending(t *testing.T, member string, f contributions.Fields) contributions.Contribution {
	t.Helper()
	seq++
	id := h.upload(t, member, fmt.Appendf(nil, "proof %d", seq), "image/jpeg")
	c, err := h.svc.Create(t.Context(), member, nil, contributions.Submission{Fields: f, EvidenceIDs: []string{id}, DeviceOCR: "GHS"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (h harness) setTarget(t *testing.T, member, month string) {
	t.Helper()
	if _, err := h.pool.Exec(context.Background(), `UPDATE member SET target_month = $2::date WHERE id = $1`, member, month); err != nil {
		t.Fatal(err)
	}
}

const approvedTotal = `SELECT coalesce(sum(approved_total_minor), -1)::bigint FROM member_progress WHERE member_id = $1`

func TestReviewQueue_Clear20(t *testing.T) {
	h := setup(t)
	admin := h.reviewer(t)
	want := map[string]bool{}
	for i := range 20 {
		want[h.pending(t, h.member(t), fields(int64(1000+i), 1)).ID] = true
	}
	// Without proof it never shows up.
	if _, err := h.svc.Create(t.Context(), h.member(t), nil, contributions.Submission{Fields: fields(5, 1)}); err != nil {
		t.Fatal(err)
	}

	cursor, seen := "", []string{}
	for {
		p, err := h.svc.Queue(t.Context(), cursor, 7)
		if err != nil {
			t.Fatal(err)
		}
		if p.TotalWaiting != 20 {
			t.Fatalf("totalWaiting %d", p.TotalWaiting)
		}
		for _, it := range p.Items {
			if !want[it.ContributionID] || len(it.Files) != 1 || it.DeviceOCR != "GHS" || it.MemberName == "" || it.Round != 1 {
				t.Errorf("unexpected item %+v", it)
			}
			seen = append(seen, it.ContributionID)
		}
		if cursor = p.NextCursor; cursor == "" {
			break
		}
	}
	if len(seen) != 20 {
		t.Fatalf("saw %d items, want 20", len(seen))
	}
	for i, id := range seen {
		var err error
		if i%2 == 0 {
			_, err = h.svc.Approve(t.Context(), admin, id, nil)
		} else {
			_, err = h.svc.Reject(t.Context(), admin, id, "unreadable", "")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if p, err := h.svc.Queue(t.Context(), "", 0); err != nil || p.TotalWaiting != 0 || len(p.Items) != 0 {
		t.Errorf("queue not empty: %+v %v", p, err)
	}
}

func TestDecisions(t *testing.T) {
	h := setup(t)
	admin := h.reviewer(t)

	t.Run("approval counts toward progress, and withdrawing takes it back", func(t *testing.T) {
		m := h.member(t)
		h.setTarget(t, m, "2036-12-01")
		c := h.pending(t, m, fields(250_000, 3))
		if _, err := h.svc.Approve(t.Context(), admin, c.ID, nil); err != nil {
			t.Fatal(err)
		}
		if n := h.count(t, approvedTotal, m); n != 250_000 {
			t.Errorf("approved total %d", n)
		}
		if n := h.count(t, `SELECT monthly_share_minor FROM member_progress WHERE member_id = $1 AND year = 2027`, m); n != 833_334 {
			t.Errorf("monthly share %d", n)
		}
		if n := h.count(t, `SELECT count(*) FROM contribution WHERE id = $1 AND delete_after = '2027-06-13'`, c.ID); n != 1 {
			t.Error("delete_after isn't 90 days out")
		}
		_, err := h.svc.Approve(t.Context(), admin, c.ID, nil)
		wantCode(t, err, "invalid_state")
		if _, err := h.svc.Withdraw(t.Context(), m, c.ID); err != nil {
			t.Fatal(err)
		}
		if n := h.count(t, approvedTotal, m); n != 0 {
			t.Errorf("approved total after withdrawal %d", n)
		}
	})

	t.Run("a typo fix is logged and shown to the member", func(t *testing.T) {
		m := h.member(t)
		h.setTarget(t, m, "2030-01-01")
		c := h.pending(t, m, fields(1_500, 3))
		amount, date := int64(150_000), time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
		if _, err := h.svc.Approve(t.Context(), admin, c.ID,
			&contributions.Correction{AmountMinor: &amount, Date: &date, Reason: "Missing zeros; the receipt says December"}); err != nil {
			t.Fatal(err)
		}
		got, err := h.svc.Get(t.Context(), m, c.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "approved" || got.AmountMinor != 150_000 || !got.Date.Equal(date) || got.Fix == nil ||
			fmt.Sprint(got.Fix.Fields) != "[amount contributionDate]" || got.Fix.Reason == "" {
			t.Errorf("got %+v fix %+v", got, got.Fix)
		}
		if n := h.count(t, `SELECT count(*) FROM review WHERE contribution_id = $1 AND submitted_amount_minor = 1500
		                    AND corrected_fields->'amountMinor' = '{"from": 1500, "to": 150000}'::jsonb`, c.ID); n != 1 {
			t.Error("the round doesn't hold what was sent and what was fixed")
		}
		// It counts in the year of the corrected date.
		if n := h.count(t, `SELECT approved_total_minor FROM member_progress WHERE member_id = $1 AND year = 2026`, m); n != 150_000 {
			t.Errorf("2026 total %d", n)
		}
	})

	t.Run("a fix that changes nothing, or into the future, is refused", func(t *testing.T) {
		c := h.pending(t, h.member(t), fields(700, 3))
		same, future := int64(700), today.AddDate(0, 0, 1)
		_, err := h.svc.Approve(t.Context(), admin, c.ID, &contributions.Correction{AmountMinor: &same, Reason: "no change"})
		wantCode(t, err, "validation_failed")
		_, err = h.svc.Approve(t.Context(), admin, c.ID, &contributions.Correction{Date: &future, Reason: "wrong date"})
		wantCode(t, err, "validation_failed")
		if n := h.count(t, `SELECT count(*) FROM contribution WHERE id = $1 AND status = 'pending'`, c.ID); n != 1 {
			t.Error("entry left the queue")
		}
	})

	t.Run("a rejection reaches the member, and round 2 shows round 1", func(t *testing.T) {
		m := h.member(t)
		c := h.pending(t, m, fields(800, 3))
		if _, err := h.svc.Reject(t.Context(), admin, c.ID, "amount_mismatch", "Receipt says 80"); err != nil {
			t.Fatal(err)
		}
		got, err := h.svc.Get(t.Context(), m, c.ID)
		if err != nil || got.Rejection == nil || got.Rejection.Note != "Receipt says 80" {
			t.Fatalf("got %+v %v", got, err)
		}
		_, err = h.svc.QueueItem(t.Context(), c.ID)
		wantCode(t, err, "not_found")
		if _, err := h.svc.Resubmit(t.Context(), m, c.ID, contributions.Submission{Fields: fields(8000, 3)}); err != nil {
			t.Fatal(err)
		}
		it, err := h.svc.QueueItem(t.Context(), c.ID)
		if err != nil || it.Round != 2 || len(it.Previous) != 1 || it.Previous[0].ReasonCode != "amount_mismatch" || it.Previous[0].DecidedBy == "" {
			t.Errorf("got %+v %v", it, err)
		}
	})

	t.Run("voiding a pending entry closes its round", func(t *testing.T) {
		c := h.pending(t, h.member(t), fields(900, 3))
		if _, err := h.svc.Void(t.Context(), admin, c.ID, "fraud_suspected", "Same receipt as another member"); err != nil {
			t.Fatal(err)
		}
		_, err := h.svc.QueueItem(t.Context(), c.ID)
		wantCode(t, err, "not_found")
		_, err = h.svc.Void(t.Context(), admin, c.ID, "other", "again")
		wantCode(t, err, "invalid_state")
	})

	t.Run("voiding an approved entry takes it off progress", func(t *testing.T) {
		m := h.member(t)
		h.setTarget(t, m, "2030-01-01")
		c := h.pending(t, m, fields(100_000_000, 3))
		if _, err := h.svc.Approve(t.Context(), admin, c.ID, nil); err != nil {
			t.Fatal(err)
		}
		reached := `SELECT count(*) FROM member_progress WHERE member_id = $1 AND reached_at IS NOT NULL`
		if h.count(t, reached, m) != 1 {
			t.Error("reaching the million wasn't marked")
		}
		if _, err := h.svc.Void(t.Context(), admin, c.ID, "entered_in_error", "Wrong member"); err != nil {
			t.Fatal(err)
		}
		if h.count(t, approvedTotal, m) != 0 || h.count(t, reached, m) != 0 {
			t.Error("the void left progress behind")
		}
	})

	t.Run("approvals for one member at the same time all count", func(t *testing.T) {
		m := h.member(t)
		h.setTarget(t, m, "2030-01-01")
		ids := make([]string, 0, 6)
		for i := range 6 {
			ids = append(ids, h.pending(t, m, fields(int64(1000*(i+1)), i+1)).ID)
		}
		var wg sync.WaitGroup
		for _, id := range ids {
			wg.Go(func() {
				if _, err := h.svc.Approve(context.Background(), admin, id, nil); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if n := h.count(t, approvedTotal, m); n != 21_000 {
			t.Errorf("approved total %d, want 21000", n)
		}
	})

	t.Run("two reviewers on one entry: one decision wins", func(t *testing.T) {
		c := h.pending(t, h.member(t), fields(950, 3))
		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Go(func() { _, errs[0] = h.svc.Approve(context.Background(), admin, c.ID, nil) })
		wg.Go(func() { _, errs[1] = h.svc.Reject(context.Background(), admin, c.ID, "duplicate", "") })
		wg.Wait()
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("got %v and %v, want exactly one to win", errs[0], errs[1])
		}
		loser := errs[0]
		if loser == nil {
			loser = errs[1]
		}
		wantCode(t, loser, "invalid_state")
	})

	t.Run("every look at a member's file is audited", func(t *testing.T) {
		m := h.member(t)
		c := h.pending(t, m, fields(960, 3))
		if _, err := h.svc.AdminViewURL(t.Context(), admin, c.Evidence[0].ID); err != nil {
			t.Fatal(err)
		}
		if n := h.count(t, `SELECT count(*) FROM audit_event WHERE action = 'evidence.viewed_by_admin'
		                    AND by_admin_id = $1 AND member_id = $2 AND subject_id = $3`, admin, m, c.Evidence[0].ID); n != 1 {
			t.Error("the view wasn't audited")
		}
	})

	if bad, err := progress.Check(t.Context(), h.pool); err != nil || len(bad) != 0 {
		t.Errorf("progress check: %v %v", bad, err)
	}
}

func TestRetention(t *testing.T) {
	clock := today.Add(10 * time.Hour)
	h := setup(t)
	h.svc = contributions.NewService(contributions.Options{
		DB: h.pool, Store: h.store, Now: func() time.Time { return clock },
	})
	admin, m := h.reviewer(t), h.member(t)
	gone := func(evidenceID string) bool {
		_, err := h.store.Head(context.Background(), "evidence/"+evidenceID)
		row := h.count(t, `SELECT count(*) FROM evidence WHERE id = $1 AND deleted_at IS NOT NULL AND object_key IS NULL AND device_ocr_text IS NULL`, evidenceID) == 1
		if row != (err != nil) {
			t.Errorf("bucket and row disagree about %s", evidenceID)
		}
		return row
	}
	run := func() {
		t.Helper()
		if _, err := h.svc.DeleteExpiredFiles(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	upload := func(data string) (contributions.Upload, error) {
		sum := sha256.Sum256([]byte(data))
		return h.svc.CreateUpload(t.Context(), m, "image/jpeg", int64(len(data)), sum[:])
	}
	entry := func(data string, day int) contributions.Contribution {
		t.Helper()
		c, err := h.svc.Create(t.Context(), m, nil, contributions.Submission{
			Fields: fields(int64(1000+day), day), EvidenceIDs: []string{h.upload(t, m, []byte(data), "image/jpeg")}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	approved, rejected, waiting := entry("approved", 1), entry("rejected", 5), entry("waiting", 9)
	abandoned := h.upload(t, m, []byte("never attached"), "image/jpeg")

	// One statement proving two entries: approved, and still pending.
	shared := h.upload(t, m, []byte("statement"), "image/jpeg")
	both := make([]string, 0, 2)
	for _, day := range []int{12, 13} {
		c, err := h.svc.Create(t.Context(), m, nil, contributions.Submission{Fields: fields(int64(day), day), EvidenceIDs: []string{shared}})
		if err != nil {
			t.Fatal(err)
		}
		both = append(both, c.ID)
	}
	for _, id := range []string{approved.ID, both[0]} {
		if _, err := h.svc.Approve(t.Context(), admin, id, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.Reject(t.Context(), admin, rejected.ID, "unreadable", ""); err != nil {
		t.Fatal(err)
	}

	run()
	if gone(approved.Evidence[0].ID) || gone(abandoned) {
		t.Error("deleted too early")
	}
	clock = clock.AddDate(0, 0, 8)
	run()
	if !gone(abandoned) {
		t.Error("an upload never attached survived a week")
	}
	clock = today.AddDate(0, 0, 90).Add(10 * time.Hour)
	run()
	if gone(approved.Evidence[0].ID) {
		t.Error("deleted on day 90; it should go the day after")
	}
	clock = clock.AddDate(0, 0, 1)
	run()
	if !gone(approved.Evidence[0].ID) {
		t.Error("approved file still there after 90 days")
	}
	if gone(rejected.Evidence[0].ID) || gone(waiting.Evidence[0].ID) || gone(shared) {
		t.Error("deleted a file that's still needed")
	}
	got, err := h.svc.Get(t.Context(), m, approved.ID)
	if err != nil || got.AmountMinor != 1001 || len(got.Evidence) != 1 || got.Evidence[0].Available {
		t.Errorf("the entry should stay, with its file marked gone: %+v %v", got, err)
	}

	clock = today.AddDate(0, 0, 121).Add(10 * time.Hour)
	run()
	if !gone(rejected.Evidence[0].ID) {
		t.Error("rejected file still there after 120 days")
	}
	// The same photo can come back for the rejected entry, not for the approved one.
	if _, err := upload("rejected"); err != nil {
		t.Errorf("sending a rejected entry's file again: %v", err)
	}
	_, err = upload("approved")
	wantCode(t, err, "duplicate_file")
}

func TestDecisions_TellTheMember(t *testing.T) {
	h := setup(t)
	admin, m := h.reviewer(t), h.member(t)
	last := func() (kind, text string) {
		if err := h.pool.QueryRow(context.Background(),
			`SELECT type, title || ' ' || body FROM notification WHERE member_id = $1 ORDER BY id DESC LIMIT 1`, m).Scan(&kind, &text); err != nil {
			t.Fatal(err)
		}
		return kind, text
	}

	yes := h.pending(t, m, fields(123456, 3))
	if _, err := h.svc.Approve(t.Context(), admin, yes.ID, nil); err != nil {
		t.Fatal(err)
	}
	if kind, text := last(); kind != "contribution_approved" || !strings.Contains(text, "3 March") || strings.Contains(text, "1234") {
		t.Errorf("approved: %s %q", kind, text)
	}

	no := h.pending(t, m, fields(700, 4))
	if _, err := h.svc.Reject(t.Context(), admin, no.ID, "unreadable", "private note"); err != nil {
		t.Fatal(err)
	}
	if kind, text := last(); kind != "contribution_rejected" || !strings.Contains(text, "couldn't read the image") || strings.Contains(text, "private note") {
		t.Errorf("rejected: %s %q", kind, text)
	}

	// A decision that's refused says nothing.
	if _, err := h.svc.Approve(t.Context(), admin, no.ID, nil); err == nil {
		t.Error("a rejected entry was approved")
	}
	if n := h.count(t, `SELECT count(*) FROM notification`); n != 2 {
		t.Errorf("%d messages, want 2", n)
	}
	if n := h.count(t, `SELECT count(*) FROM river_job WHERE kind = 'push_send'`); n != 2 {
		t.Errorf("%d pushes queued, want 2", n)
	}
}
