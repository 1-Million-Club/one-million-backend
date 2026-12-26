package jobs_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/jobs"
	"github.com/1-Million-Club/one-million-backend/internal/leaderboard"
	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
	"github.com/1-Million-Club/one-million-backend/internal/testdb"
)

// The daily jobs run when the API starts, and a restart the same day
// doesn't run them again.
func TestDailyJobs_RunOnceOnStart(t *testing.T) {
	pool := testdb.New(t)
	log := slog.New(slog.DiscardHandler)
	svc := contributions.NewService(contributions.Options{DB: pool, Store: &storage.Fake{}, Logger: log})

	inbox, err := notify.NewService(notify.Options{DB: pool, Logger: log})
	if err != nil {
		t.Fatal(err)
	}

	count := func(where string) int {
		var n int
		if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM river_job WHERE kind <> 'monthly_nudge' AND `+where).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for range 2 {
		client, err := jobs.New(jobs.Options{DB: pool, Contributions: svc, Leaderboard: leaderboard.NewService(pool, nil), Notify: inbox, Logger: log})
		if err != nil {
			t.Fatal(err)
		}
		if err := client.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(20 * time.Second)
		for count(`state = 'completed'`) < 4 && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
		// Give the second start time to enqueue, if it were going to.
		time.Sleep(time.Second)
		if err := client.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if done, all := count(`state = 'completed'`), count(`true`); done != 4 || all != 4 {
		t.Errorf("%d completed of %d jobs, want 4 of 4", done, all)
	}
}
