package contributions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	unlinkedKeep   = 7 * 24 * time.Hour
	retentionBatch = 200
	deleteTimeout  = 30 * time.Second
	idempotencyTTL = 24 * time.Hour
)

// expired is true for a file no entry needs any more: every linked entry is
// past its delete_after, or it was never attached and is a week old (DB-17).
// $1 is today in Accra, $2 the cutoff for files never attached.
const expired = `e.deleted_at IS NULL AND CASE
	WHEN EXISTS (SELECT 1 FROM contribution_evidence_link l WHERE l.evidence_id = e.id)
	THEN NOT EXISTS (SELECT 1 FROM contribution_evidence_link l JOIN contribution c ON c.id = l.contribution_id
	                 WHERE l.evidence_id = e.id AND (c.delete_after IS NULL OR c.delete_after >= $1))
	ELSE e.created_at < $2 END`

// DeleteExpiredFiles deletes proof files past their date from the bucket and
// clears their text. The entries, and a row saying there was a file, stay.
// One file failing doesn't stop the rest; the next run tries it again.
func (s *Service) DeleteExpiredFiles(ctx context.Context) (deleted int, err error) {
	if s.store == nil {
		return 0, nil // no bucket, so no files
	}
	today, unlinkedBefore := s.today(), s.now().Add(-unlinkedKeep)
	var failed []error
	last := "00000000-0000-0000-0000-000000000000"
	for {
		rows, err := s.db.Query(ctx,
			`SELECT e.id FROM evidence e WHERE `+expired+` AND e.id > $3 ORDER BY e.id LIMIT $4`,
			today, unlinkedBefore, last, retentionBatch)
		if err != nil {
			return deleted, err
		}
		found, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return deleted, err
		}
		for _, id := range found {
			done, err := s.deleteFile(ctx, id, today, unlinkedBefore)
			if err != nil {
				failed = append(failed, fmt.Errorf("file %s: %w", id, err))
			}
			if done {
				deleted++
			}
		}
		if len(found) < retentionBatch || ctx.Err() != nil {
			return deleted, errors.Join(failed...)
		}
		last = found[len(found)-1]
	}
}

// deleteFile removes one file. It locks the entries, then the file, in the
// order a resubmit does, and checks again: a resubmit may have just claimed it.
func (s *Service) deleteFile(ctx context.Context, id string, today, unlinkedBefore time.Time) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, deleteTimeout)
	defer cancel()
	done := false
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`SELECT 1 FROM contribution WHERE id IN (SELECT contribution_id FROM contribution_evidence_link WHERE evidence_id = $1)
			 ORDER BY id FOR UPDATE`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM evidence WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		var key *string
		err := tx.QueryRow(ctx, `SELECT e.object_key FROM evidence e WHERE `+expired+` AND e.id = $3`, today, unlinkedBefore, id).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// The bucket first: if the commit fails, the next run deletes again.
		if key != nil {
			if err := s.store.Delete(ctx, *key); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx,
			`UPDATE evidence SET object_key = NULL, device_ocr_text = NULL, pdf_text = NULL, deleted_at = $2 WHERE id = $1`, id, s.now())
		done = err == nil
		return err
	})
	return done && err == nil, err
}

// DeleteOldIdempotencyRecords drops records past their 24 hours (DB-22).
func (s *Service) DeleteOldIdempotencyRecords(ctx context.Context) (int64, error) {
	tag, err := s.db.Exec(ctx, `DELETE FROM idempotency_record WHERE created_at < $1`, s.now().Add(-idempotencyTTL))
	return tag.RowsAffected(), err
}
