package members_test

import (
	"context"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

func TestDisplayName(t *testing.T) {
	for _, c := range []struct {
		name string
		real bool
		want string
	}{
		{"Josiah Kwarteng", false, "Kola 7"}, {"Josiah Kwarteng", true, "Josiah K."}, {"Josiah Nana ofori", true, "Josiah O."},
		{"Josiah", true, "Josiah"}, {"Ama Ɔbaa", true, "Ama Ɔ."}, {" ", true, "Kola 7"},
	} {
		if got := members.DisplayName(c.name, "Kola 7", c.real); got != c.want {
			t.Errorf("%q, real %v: got %q, want %q", c.name, c.real, got, c.want)
		}
	}
}

func TestProfile(t *testing.T) {
	pool := testdb.New(t)
	svc := members.NewService(members.Options{DB: pool, Now: func() time.Time { return month(2027, 3) }})
	var id string
	if err := pool.QueryRow(context.Background(),
		`WITH other AS (INSERT INTO member (name, phone, username, intake_year) VALUES ('Other', '+233240000002', 'Bold Volta 11', 2026))
		 INSERT INTO member (name, phone, username, intake_year) VALUES ('Josiah Kwarteng', '+233240000001', 'Kola 7', 2026) RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	set := func(name string) (members.Profile, error) { return svc.UpdateProfile(t.Context(), id, &name, nil) }
	audits := func() (n int) {
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM audit_event WHERE member_id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	p, err := svc.Profile(t.Context(), id)
	if err != nil || p.Active || p.CohortYear != 2026 || p.TargetMonth != nil {
		t.Fatalf("a lapsed 2026 member: %+v, %v", p, err)
	}
	if _, err := pool.Exec(context.Background(),
		`WITH c AS (INSERT INTO cohort (year, name, starts_on) VALUES (2027, '2027', '2027-01-01') RETURNING id)
		 INSERT INTO membership_period (member_id, cohort_id) SELECT $1, id FROM c`, id); err != nil {
		t.Fatal(err)
	}
	if p, err = svc.Profile(t.Context(), id); err != nil || !p.Active || p.CohortYear != 2027 {
		t.Fatalf("renewed: %+v, %v", p, err)
	}

	if p, err = set("Dickson  Kwashitey"); err != nil || p.Username != "Dickson Kwashitey" {
		t.Errorf("a real name was refused: %+v, %v", p, err)
	}
	if _, err = set("Dickson Kwashitey"); err != nil || audits() != 1 {
		t.Errorf("the same name again: %v, %d audit rows, want 1", err, audits())
	}
	_, err = set("BOLD volta 11")
	wantCode(t, err, "username_taken")
	for _, bad := range []string{"1MC Admin", "f-u-c-k", "Big Sh1t", "shit42", "ab", "-nope-"} {
		_, err = set(bad)
		wantCode(t, err, "validation_failed")
	}

	yes := true
	if p, err = svc.UpdateProfile(t.Context(), id, nil, &yes); err != nil || !p.ShowRealName || p.Username != "Dickson Kwashitey" || audits() != 2 {
		t.Errorf("name display: %+v, %v, %d audit rows", p, err, audits())
	}

	seed, err := svc.ShuffleAvatar(t.Context(), id)
	if err != nil || len(seed) != 32 || seed == p.AvatarSeed {
		t.Errorf("shuffle: %q, was %q, %v", seed, p.AvatarSeed, err)
	}
}
