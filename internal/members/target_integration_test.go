package members_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

func month(y int, m time.Month) time.Time { return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC) }

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var e *httpx.Error
	if !errors.As(err, &e) || e.Code != code {
		t.Fatalf("got error %v, want code %s", err, code)
	}
}

func TestTarget(t *testing.T) {
	pool := testdb.New(t)
	now := time.Date(2027, 3, 15, 10, 0, 0, 0, time.UTC)
	svc := members.NewService(members.Options{DB: pool, Now: func() time.Time { return now }})

	var seq int
	newMember := func(t *testing.T) string {
		t.Helper()
		seq++
		var id string
		if err := pool.QueryRow(context.Background(),
			`INSERT INTO member (name, phone, username, intake_year) VALUES ('Test Member', $1, $2, 2027) RETURNING id`,
			fmt.Sprintf("+23324%07d", seq), fmt.Sprintf("Steady Kente %d", seq),
		).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}

	t.Run("a new member has no target and can set one", func(t *testing.T) {
		got, err := svc.GetTarget(t.Context(), newMember(t))
		if err != nil {
			t.Fatal(err)
		}
		if !got.Month.IsZero() || !got.CanChangeFrom.IsZero() {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("first set, then one change a year", func(t *testing.T) {
		id := newMember(t)
		got, err := svc.SetTarget(t.Context(), id, month(2040, time.June))
		if err != nil {
			t.Fatal(err)
		}
		if !got.Month.Equal(month(2040, time.June)) || !got.CanChangeFrom.IsZero() {
			t.Errorf("after first set: %+v", got)
		}

		got, err = svc.SetTarget(t.Context(), id, month(2042, time.January))
		if err != nil {
			t.Fatal(err)
		}
		if !got.CanChangeFrom.Equal(month(2028, time.January)) {
			t.Errorf("after the change, canChangeFrom = %v", got.CanChangeFrom)
		}

		_, err = svc.SetTarget(t.Context(), id, month(2043, time.January))
		wantCode(t, err, "target_change_used")

		// Asking for the month it already has is fine, and changes nothing.
		if _, err := svc.SetTarget(t.Context(), id, month(2042, time.January)); err != nil {
			t.Errorf("setting the same month: %v", err)
		}

		var kinds []string
		rows, err := pool.Query(context.Background(),
			`SELECT kind FROM target_change WHERE member_id = $1 ORDER BY id`, id)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				t.Fatal(err)
			}
			kinds = append(kinds, k)
		}
		if len(kinds) != 2 || kinds[0] != "first_set" || kinds[1] != "change" {
			t.Errorf("log = %v", kinds)
		}

		var current time.Time
		if err := pool.QueryRow(context.Background(), `SELECT target_month FROM member WHERE id = $1`, id).Scan(&current); err != nil {
			t.Fatal(err)
		}
		if !current.Equal(month(2042, time.January)) {
			t.Errorf("member.target_month = %v", current)
		}

		got, err = svc.GetTarget(t.Context(), id)
		if err != nil || !got.CanChangeFrom.Equal(month(2028, time.January)) {
			t.Errorf("GetTarget: %+v %v", got, err)
		}
	})

	t.Run("next year it can change again", func(t *testing.T) {
		id := newMember(t)
		if _, err := svc.SetTarget(t.Context(), id, month(2040, time.June)); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SetTarget(t.Context(), id, month(2041, time.June)); err != nil {
			t.Fatal(err)
		}
		later := members.NewService(members.Options{DB: pool, Now: func() time.Time { return now.AddDate(1, 0, 0) }})
		if _, err := later.SetTarget(t.Context(), id, month(2042, time.June)); err != nil {
			t.Errorf("next year's change: %v", err)
		}
	})

	t.Run("this month is allowed; the past and 30+ years out are not", func(t *testing.T) {
		id := newMember(t)
		_, err := svc.SetTarget(t.Context(), id, month(2027, time.February))
		wantCode(t, err, "validation_failed")
		_, err = svc.SetTarget(t.Context(), id, month(2057, time.April))
		wantCode(t, err, "validation_failed")
		if _, err := svc.SetTarget(t.Context(), id, month(2057, time.March)); err != nil {
			t.Errorf("exactly 30 years out: %v", err)
		}
		other := newMember(t)
		if _, err := svc.SetTarget(t.Context(), other, month(2027, time.March)); err != nil {
			t.Errorf("this month: %v", err)
		}
	})
}
