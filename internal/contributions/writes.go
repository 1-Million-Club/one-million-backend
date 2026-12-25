package contributions

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1-Million-Club/one-million-backend/internal/progress"
)

// Submission is a new entry: its fields, plus proof if there is any.
type Submission struct {
	Fields
	EvidenceIDs []string
	DeviceOCR   string
}

const routeCreate = "POST /contributions"

// claimKey records an Idempotency-Key in the same transaction as the write.
// It returns the id of the contribution an earlier identical request made,
// or "" if this request is the first (DB-22).
func claimKey(ctx context.Context, tx pgx.Tx, memberID string, key uuid.UUID, hash []byte) (replay string, recordID int64, err error) {
	err = tx.QueryRow(ctx,
		`INSERT INTO idempotency_record (key, actor_kind, by_member_id, route, request_hash)
		 VALUES ($1, 'member', $2, $3, $4)
		 ON CONFLICT (actor_kind, coalesce(by_member_id, by_admin_id), route, key) DO NOTHING
		 RETURNING id`, key, memberID, routeCreate, hash).Scan(&recordID)
	if err == nil {
		return "", recordID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", 0, err
	}
	var (
		storedHash []byte
		id         *string
		done       bool
	)
	if err := tx.QueryRow(ctx,
		`SELECT request_hash, response_body->>'contributionId', completed_at IS NOT NULL FROM idempotency_record
		 WHERE actor_kind = 'member' AND by_member_id = $1 AND route = $2 AND key = $3`,
		memberID, routeCreate, key).Scan(&storedHash, &id, &done); err != nil {
		return "", 0, err
	}
	switch {
	case !slices.Equal(storedHash, hash):
		return "", 0, ErrIdempotencyReused
	case !done || id == nil:
		return "", 0, ErrInProgress
	}
	return *id, 0, nil
}

func requestHash(sub Submission) []byte {
	b, _ := json.Marshal(struct {
		Type, Date, Institution, Reference, Note, OCR string
		Amount                                        int64
		Evidence                                      []string
	}{sub.Type, sub.Date.Format(dateLayout), sub.Institution, sub.Reference, sub.Note, sub.DeviceOCR, sub.AmountMinor, sub.EvidenceIDs})
	h := sha256.Sum256(b)
	return h[:]
}

func unique(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// Create records a contribution. With proof it goes to review as pending;
// without, it's recorded. A repeated Idempotency-Key with the same body
// returns the entry the first request made.
func (s *Service) Create(ctx context.Context, memberID string, key *uuid.UUID, sub Submission) (Contribution, error) {
	f, err := s.clean(sub.Fields)
	if err != nil {
		return Contribution{}, err
	}
	sub.Fields, sub.EvidenceIDs = f, unique(sub.EvidenceIDs)

	var id string
	var pdfs []string
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var recordID int64
		if key != nil {
			replay, rid, err := claimKey(ctx, tx, memberID, *key, requestHash(sub))
			if err != nil {
				return err
			}
			if replay != "" {
				id = replay
				return nil
			}
			recordID = rid
		}

		status := statusRecorded
		if len(sub.EvidenceIDs) > 0 {
			status = statusPending
		}
		if err := tx.QueryRow(ctx,
			`INSERT INTO contribution (member_id, type, amount_minor, contribution_date, institution, reference, note,
			                           status, source, created_at, status_changed_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'app', $9, $9) RETURNING id`,
			memberID, f.Type, f.AmountMinor, f.Date, nullable(f.Institution), nullable(f.Reference), nullable(f.Note),
			status, s.now()).Scan(&id); err != nil {
			return err
		}

		if status == statusRecorded {
			if err := s.revise(ctx, tx, memberID, id, statusRecorded, status, nil, nil); err != nil {
				return err
			}
		} else {
			var err error
			if pdfs, err = s.confirmUploads(ctx, tx, memberID, sub.EvidenceIDs); err != nil {
				return err
			}
			if err := s.link(ctx, tx, memberID, id, sub.EvidenceIDs, sub.DeviceOCR); err != nil {
				return err
			}
			reviewID, err := s.openRound(ctx, tx, memberID, id, f)
			if err != nil {
				return err
			}
			if err := s.revise(ctx, tx, memberID, id, "submitted", status, &reviewID, nil); err != nil {
				return err
			}
		}

		if recordID != 0 {
			body, _ := json.Marshal(map[string]string{"contributionId": id})
			if _, err := tx.Exec(ctx,
				`UPDATE idempotency_record SET response_status = 201, response_body = $2, completed_at = $3 WHERE id = $1`,
				recordID, body, s.now()); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return Contribution{}, err
	}
	s.extractPDFs(ctx, pdfs)
	return s.Get(ctx, memberID, id)
}

// Update is a partial edit. Nil fields stay as they are.
type Update struct {
	Type        *string
	AmountMinor *int64
	Date        *time.Time
	Institution *string
	Reference   *string
	Note        *string
}

// Edit changes a recorded entry. Entries in or past review change only
// through a resubmit.
func (s *Service) Edit(ctx context.Context, memberID, id string, u Update) (Contribution, error) {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r, err := lockRow(ctx, tx, memberID, id)
		if err != nil {
			return err
		}
		if r.Status != statusRecorded {
			return ErrInvalidState
		}
		next := r.Fields
		if u.Type != nil {
			next.Type = *u.Type
		}
		if u.AmountMinor != nil {
			next.AmountMinor = *u.AmountMinor
		}
		if u.Date != nil {
			next.Date = *u.Date
		}
		if u.Institution != nil {
			next.Institution = *u.Institution
		}
		if u.Reference != nil {
			next.Reference = *u.Reference
		}
		if u.Note != nil {
			next.Note = *u.Note
		}
		if next, err = s.clean(next); err != nil {
			return err
		}
		changes := diff(r.Fields, next)
		if len(changes) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx,
			`UPDATE contribution SET type = $2, amount_minor = $3, contribution_date = $4,
			        institution = $5, reference = $6, note = $7 WHERE id = $1`,
			id, next.Type, next.AmountMinor, next.Date, nullable(next.Institution), nullable(next.Reference), nullable(next.Note)); err != nil {
			return err
		}
		return s.revise(ctx, tx, memberID, id, "edited", statusRecorded, nil, changes)
	})
	if err != nil {
		return Contribution{}, err
	}
	return s.Get(ctx, memberID, id)
}

// AttachEvidence adds proof to a recorded entry and sends it to review.
func (s *Service) AttachEvidence(ctx context.Context, memberID, id string, evidenceIDs []string, ocr string) (Contribution, error) {
	evidenceIDs = unique(evidenceIDs)
	var pdfs []string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r, err := lockRow(ctx, tx, memberID, id)
		if err != nil {
			return err
		}
		if r.Status != statusRecorded {
			return ErrInvalidState
		}
		if pdfs, err = s.confirmUploads(ctx, tx, memberID, evidenceIDs); err != nil {
			return err
		}
		if err := s.link(ctx, tx, memberID, id, evidenceIDs, ocr); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE contribution SET status = 'pending' WHERE id = $1`, id); err != nil {
			return err
		}
		reviewID, err := s.openRound(ctx, tx, memberID, id, r.Fields)
		if err != nil {
			return err
		}
		return s.revise(ctx, tx, memberID, id, "proof_attached", statusPending, &reviewID, nil)
	})
	if err != nil {
		return Contribution{}, err
	}
	s.extractPDFs(ctx, pdfs)
	return s.Get(ctx, memberID, id)
}

// Resubmit fixes a rejected entry and sends it back to review. New proof
// replaces the current files; without it, the current files must still exist.
func (s *Service) Resubmit(ctx context.Context, memberID, id string, sub Submission) (Contribution, error) {
	f, err := s.clean(sub.Fields)
	if err != nil {
		return Contribution{}, err
	}
	evidenceIDs := unique(sub.EvidenceIDs)
	var pdfs []string
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r, err := lockRow(ctx, tx, memberID, id)
		if err != nil {
			return err
		}
		if r.Status != statusRejected {
			return ErrInvalidState
		}
		if len(evidenceIDs) > 0 {
			if pdfs, err = s.confirmUploads(ctx, tx, memberID, evidenceIDs); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx,
				`UPDATE contribution_evidence_link SET is_current = false
				 WHERE contribution_id = $1 AND is_current AND NOT (evidence_id = ANY($2::uuid[]))`, id, evidenceIDs); err != nil {
				return err
			}
			if err := s.link(ctx, tx, memberID, id, evidenceIDs, sub.DeviceOCR); err != nil {
				return err
			}
		}
		var current int
		if err := tx.QueryRow(ctx,
			`SELECT count(*) FROM contribution_evidence_link l JOIN evidence e ON e.id = l.evidence_id
			 WHERE l.contribution_id = $1 AND l.is_current AND e.deleted_at IS NULL`, id).Scan(&current); err != nil {
			return err
		}
		if current == 0 {
			return ErrEvidenceRequired
		}
		if _, err := tx.Exec(ctx,
			`UPDATE contribution SET type = $2, amount_minor = $3, contribution_date = $4, institution = $5,
			        reference = $6, note = $7, status = 'pending', delete_after = NULL WHERE id = $1`,
			id, f.Type, f.AmountMinor, f.Date, nullable(f.Institution), nullable(f.Reference), nullable(f.Note)); err != nil {
			return err
		}
		reviewID, err := s.openRound(ctx, tx, memberID, id, f)
		if err != nil {
			return err
		}
		return s.revise(ctx, tx, memberID, id, "resubmitted", statusPending, &reviewID, diff(r.Fields, f))
	})
	if err != nil {
		return Contribution{}, err
	}
	s.extractPDFs(ctx, pdfs)
	return s.Get(ctx, memberID, id)
}

// Withdraw takes a recorded, pending or approved entry out of every count.
// An open review round closes with it.
func (s *Service) Withdraw(ctx context.Context, memberID, id string) (Contribution, error) {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r, err := lockRow(ctx, tx, memberID, id)
		if err != nil {
			return err
		}
		if r.Status != statusRecorded && r.Status != statusPending && r.Status != statusApproved {
			return ErrInvalidState
		}
		var reviewID *int64
		if r.Status == statusPending {
			var rid int64
			err := tx.QueryRow(ctx,
				`UPDATE review SET closed_by_withdrawal_at = $2
				 WHERE contribution_id = $1 AND decided_at IS NULL AND closed_by_withdrawal_at IS NULL RETURNING id`,
				id, s.now()).Scan(&rid)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				reviewID = &rid
			}
		}
		var hasFiles bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM contribution_evidence_link WHERE contribution_id = $1)`, id).Scan(&hasFiles); err != nil {
			return err
		}
		var deleteAfter *time.Time
		if hasFiles {
			d := deleteAfterWithdrawal(s.today())
			deleteAfter = &d
		}
		if _, err := tx.Exec(ctx,
			`UPDATE contribution SET status = 'withdrawn', delete_after = $2 WHERE id = $1`, id, deleteAfter); err != nil {
			return err
		}
		if err := s.revise(ctx, tx, memberID, id, "withdrawn", statusWithdrawn, reviewID, nil); err != nil {
			return err
		}
		if r.Status != statusApproved {
			return nil
		}
		return progress.Refresh(ctx, tx, memberID, r.Date.Year(), s.now())
	})
	if err != nil {
		return Contribution{}, err
	}
	return s.Get(ctx, memberID, id)
}
