// Package jobs runs the daily background work on River, inside the API
// process. River elects one leader, so several API instances still run each
// job once.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/1-Million-Club/one-million-backend/internal/contributions"
	"github.com/1-Million-Club/one-million-backend/internal/leaderboard"
	"github.com/1-Million-Club/one-million-backend/internal/members"
	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

const (
	day        = 24 * time.Hour
	quietHour  = 2 // 02:00 in Accra
	jobTimeout = 30 * time.Minute
)

// daily runs once a day at an hour in Accra.
type daily struct{ hour int }

// Next returns the next run after current.
func (d daily) Next(current time.Time) time.Time {
	t := current.In(members.Accra)
	next := time.Date(t.Year(), t.Month(), t.Day(), d.hour, 0, 0, 0, members.Accra)
	if !next.After(t) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// Jobs run at most once a day each: a restart also enqueues them, in case
// the API was down at 02:00, and the unique rule drops the extra one.
func onceADay() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByPeriod: day}}
}

// RetentionArgs deletes proof files past their date.
type RetentionArgs struct{}

// Kind names the job.
func (RetentionArgs) Kind() string { return "evidence_retention" }

// InsertOpts limits it to once a day.
func (RetentionArgs) InsertOpts() river.InsertOpts { return onceADay() }

type retentionWorker struct {
	river.WorkerDefaults[RetentionArgs]
	svc *contributions.Service
	log *slog.Logger
}

// Work runs the job.
func (w *retentionWorker) Work(ctx context.Context, _ *river.Job[RetentionArgs]) error {
	n, err := w.svc.DeleteExpiredFiles(ctx)
	w.log.InfoContext(ctx, "proof files past their date deleted", "deleted", n)
	return err
}

// CleanupArgs deletes expired idempotency records.
type CleanupArgs struct{}

// Kind names the job.
func (CleanupArgs) Kind() string { return "idempotency_cleanup" }

// InsertOpts limits it to once a day.
func (CleanupArgs) InsertOpts() river.InsertOpts { return onceADay() }

type cleanupWorker struct {
	river.WorkerDefaults[CleanupArgs]
	svc *contributions.Service
}

// Work runs the job.
func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[CleanupArgs]) error {
	_, err := w.svc.DeleteOldIdempotencyRecords(ctx)
	return err
}

// ProgressCheckArgs opens the year for members who need it, then compares
// stored progress with a fresh sum (DB-18).
type ProgressCheckArgs struct{}

// Kind names the job.
func (ProgressCheckArgs) Kind() string { return "progress_check" }

// InsertOpts limits it to once a day.
func (ProgressCheckArgs) InsertOpts() river.InsertOpts { return onceADay() }

type progressWorker struct {
	river.WorkerDefaults[ProgressCheckArgs]
	db  *pgxpool.Pool
	log *slog.Logger
}

// Work runs the job.
func (w *progressWorker) Work(ctx context.Context, _ *river.Job[ProgressCheckArgs]) error {
	now := time.Now()
	opened, err := progress.OpenYear(ctx, w.db, now.In(members.Accra).Year(), now)
	if err != nil {
		return err
	}
	if opened > 0 {
		w.log.InfoContext(ctx, "member progress opened for the year", "members", opened)
	}
	found, err := progress.Check(ctx, w.db)
	if err != nil {
		return err
	}
	for _, m := range found {
		w.log.ErrorContext(ctx, "member_progress doesn't match approved contributions", "memberId", m.MemberID, "year", m.Year)
	}
	return nil
}

// BoardLockArgs locks last month's leaderboard from the 5th. It runs every
// midnight, so a missed 5th is caught up the next day.
type BoardLockArgs struct{}

// Kind names the job.
func (BoardLockArgs) Kind() string { return "leaderboard_lock" }

// InsertOpts limits it to once a day.
func (BoardLockArgs) InsertOpts() river.InsertOpts { return onceADay() }

type boardLockWorker struct {
	river.WorkerDefaults[BoardLockArgs]
	svc *leaderboard.Service
	log *slog.Logger
}

// Work runs the job.
func (w *boardLockWorker) Work(ctx context.Context, _ *river.Job[BoardLockArgs]) error {
	n, err := w.svc.Lock(ctx)
	if n > 0 {
		w.log.InfoContext(ctx, "last month's leaderboard locked", "members", n)
	}
	return err
}

// New builds the River client. Call Start to run it and Stop to drain it.
func New(db *pgxpool.Pool, svc *contributions.Service, boards *leaderboard.Service, log *slog.Logger) (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &retentionWorker{svc: svc, log: log})
	river.AddWorker(workers, &cleanupWorker{svc: svc})
	river.AddWorker(workers, &progressWorker{db: db, log: log})
	river.AddWorker(workers, &boardLockWorker{svc: boards, log: log})

	onStart := &river.PeriodicJobOpts{RunOnStart: true}
	client, err := river.NewClient(riverpgxv5.New(db), &river.Config{
		Logger:     log,
		JobTimeout: jobTimeout,
		Queues:     map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 2}},
		Workers:    workers,
		PeriodicJobs: []*river.PeriodicJob{
			river.NewPeriodicJob(daily{hour: quietHour}, func() (river.JobArgs, *river.InsertOpts) { return RetentionArgs{}, nil }, onStart),
			river.NewPeriodicJob(daily{hour: quietHour}, func() (river.JobArgs, *river.InsertOpts) { return CleanupArgs{}, nil }, onStart),
			river.NewPeriodicJob(daily{hour: quietHour}, func() (river.JobArgs, *river.InsertOpts) { return ProgressCheckArgs{}, nil }, onStart),
			river.NewPeriodicJob(daily{hour: 0}, func() (river.JobArgs, *river.InsertOpts) { return BoardLockArgs{}, nil }, onStart),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("jobs: %w", err)
	}
	return client, nil
}
