package contributions

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1-Million-Club/one-million-backend/internal/notify"
	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
	"github.com/1-Million-Club/one-million-backend/internal/progress"
	"github.com/1-Million-Club/one-million-backend/internal/storage"
)

// How long files are kept after a decision, in days (DB-17).
const (
	keepAfterApproval  = 90
	keepAfterRejection = 120 // 30 to resubmit, then 90
	keepAfterVoid      = 90
)

// rejectionLabels are shown to the member.
var rejectionLabels = map[string]string{
	"unreadable":         "We couldn't read the image",
	"amount_mismatch":    "The amount doesn't match the proof",
	"date_mismatch":      "The date doesn't match the proof",
	"duplicate":          "This looks like one you've already added",
	"not_a_contribution": "This isn't proof of savings or an investment",
}

var voidLabels = map[string]string{
	"duplicate":        "Duplicate",
	"entered_in_error": "Entered in error",
	"fraud_suspected":  "Suspected fraud",
	"member_request":   "Asked for by the member",
	"other":            "Other",
}

// Decision is what a reviewer's action left the entry as.
type Decision struct {
	ContributionID string
	Status         string
	DecidedAt      time.Time
}

// Correction is a reviewer's fix for an obvious typo. Nil fields stay as
// they are. The member sees which fields changed, and the reason.
type Correction struct {
	AmountMinor *int64
	Date        *time.Time
	Institution *string
	Reference   *string
	Reason      string
}

// lockAnyRow loads and locks a contribution for a reviewer, whoever owns it.
func lockAnyRow(ctx context.Context, tx pgx.Tx, id string) (r row, memberID string, err error) {
	err = tx.QueryRow(ctx, `SELECT member_id FROM contribution WHERE id = $1`, id).Scan(&memberID)
	if errors.Is(err, pgx.ErrNoRows) {
		return row{}, "", ErrNotFound
	}
	if err != nil {
		return row{}, "", err
	}
	r, err = lockRow(ctx, tx, memberID, id)
	return r, memberID, err
}

// openReview finds the open round of a pending entry.
func openReview(ctx context.Context, tx pgx.Tx, contributionID string) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx,
		`SELECT id FROM review WHERE contribution_id = $1
		   AND decided_at IS NULL AND closed_by_withdrawal_at IS NULL AND closed_by_void_at IS NULL`, contributionID).Scan(&id)
	return id, err
}

// tell puts a message in the member's inbox and queues its push, in tx.
func (s *Service) tell(ctx context.Context, tx pgx.Tx, m notify.Message) error {
	if s.notify == nil {
		return nil
	}
	_, err := s.notify.Create(ctx, tx, m)
	return err
}

// Approve makes a pending entry count for the leaderboard, fixing an
// obvious typo first if the reviewer sent one.
func (s *Service) Approve(ctx context.Context, adminID, id string, fix *Correction) (Decision, error) {
	now := s.now()
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r, memberID, err := lockAnyRow(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Status != statusPending {
			return ErrInvalidState
		}
		reviewID, err := openReview(ctx, tx, id)
		if err != nil {
			return err
		}

		final := r.Fields
		var changes map[string]any
		if fix != nil {
			if final, err = s.correct(r.Fields, *fix); err != nil {
				return err
			}
			changes = diff(r.Fields, final)
		}
		if _, err := tx.Exec(ctx,
			`UPDATE contribution SET amount_minor = $2, contribution_date = $3, institution = $4, reference = $5,
			        status = 'approved', delete_after = $6 WHERE id = $1`,
			id, final.AmountMinor, final.Date, nullable(final.Institution), nullable(final.Reference),
			s.today().AddDate(0, 0, keepAfterApproval)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE review SET decision = 'approved', decided_at = $2, decided_by_admin_id = $3, corrected_fields = $4 WHERE id = $1`,
			reviewID, now, adminID, correctedFields(changes)); err != nil {
			return err
		}
		rev := revision{ContributionID: id, StatusAfter: statusApproved, ReviewID: &reviewID, AdminID: adminID}
		if len(changes) > 0 {
			typo := rev
			// The fix lands while the entry is still pending; the approval follows it.
			typo.Kind, typo.StatusAfter, typo.Changes, typo.ReasonNote = "typo_fixed", statusPending, changes, strings.TrimSpace(fix.Reason)
			if err := s.write(ctx, tx, typo); err != nil {
				return err
			}
		}
		rev.Kind = statusApproved
		if err := s.write(ctx, tx, rev); err != nil {
			return err
		}
		if err := s.tell(ctx, tx, notify.Approved(memberID, id, final.Date)); err != nil {
			return err
		}
		return progress.Refresh(ctx, tx, memberID, final.Date.Year(), now)
	})
	if err != nil {
		return Decision{}, err
	}
	return Decision{ContributionID: id, Status: statusApproved, DecidedAt: now}, nil
}

// correct applies a typo fix and checks the result as if the member had
// entered it.
func (s *Service) correct(f Fields, fix Correction) (Fields, error) {
	if len(strings.TrimSpace(fix.Reason)) < 3 {
		return Fields{}, httpx.Validation("Say why you're fixing this", httpx.FieldError{Field: "correction.reason", Code: "required"})
	}
	out := f
	if fix.AmountMinor != nil {
		out.AmountMinor = *fix.AmountMinor
	}
	if fix.Date != nil {
		out.Date = *fix.Date
	}
	if fix.Institution != nil {
		out.Institution = *fix.Institution
	}
	if fix.Reference != nil {
		out.Reference = *fix.Reference
	}
	out, err := s.clean(out)
	if err != nil {
		return Fields{}, err
	}
	if len(diff(f, out)) == 0 {
		return Fields{}, httpx.Validation("The correction doesn't change anything", httpx.FieldError{Field: "correction", Code: "no_change"})
	}
	return out, nil
}

// correctedFields stores a typo fix on the round as { field: { from, to } }.
func correctedFields(changes map[string]any) any {
	if len(changes) == 0 {
		return nil
	}
	out := make(map[string]any, len(changes))
	for k, v := range changes {
		pair, _ := v.([]any)
		out[k] = map[string]any{"from": pair[0], "to": pair[1]}
	}
	return out
}

// Reject sends a pending entry back to the member with a reason.
func (s *Service) Reject(ctx context.Context, adminID, id, code, note string) (Decision, error) {
	label, ok := rejectionLabels[code]
	if !ok {
		return Decision{}, httpx.Validation("Unknown reason", httpx.FieldError{Field: "reasonCode", Code: codeNotAllowed})
	}
	note = strings.TrimSpace(note)
	now := s.now()
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r, memberID, err := lockAnyRow(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Status != statusPending {
			return ErrInvalidState
		}
		reviewID, err := openReview(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE contribution SET status = 'rejected', delete_after = $2 WHERE id = $1`,
			id, s.today().AddDate(0, 0, keepAfterRejection)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE review SET decision = 'rejected', decided_at = $2, decided_by_admin_id = $3,
			        reason_code = $4, reason_label = $5, reason_note = $6 WHERE id = $1`,
			reviewID, now, adminID, code, label, nullable(note)); err != nil {
			return err
		}
		if err := s.write(ctx, tx, revision{
			ContributionID: id, Kind: statusRejected, StatusAfter: statusRejected, ReviewID: &reviewID, AdminID: adminID,
			ReasonCode: code, ReasonLabel: label, ReasonNote: note,
		}); err != nil {
			return err
		}
		return s.tell(ctx, tx, notify.Rejected(memberID, id, r.Date, label))
	})
	if err != nil {
		return Decision{}, err
	}
	return Decision{ContributionID: id, Status: statusRejected, DecidedAt: now}, nil
}

// Void takes any live entry out of every count, for good. A pending entry's
// open round closes with it.
func (s *Service) Void(ctx context.Context, adminID, id, code, note string) (Decision, error) {
	label, ok := voidLabels[code]
	if !ok {
		return Decision{}, httpx.Validation("Unknown reason", httpx.FieldError{Field: "reasonCode", Code: codeNotAllowed})
	}
	note = strings.TrimSpace(note)
	if len(note) < 3 {
		return Decision{}, httpx.Validation("Say why you're voiding this", httpx.FieldError{Field: "note", Code: "required"})
	}
	now := s.now()
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		r, memberID, err := lockAnyRow(ctx, tx, id)
		if err != nil {
			return err
		}
		if r.Status == statusWithdrawn || r.Status == statusVoided {
			return ErrInvalidState
		}
		var reviewID *int64
		if r.Status == statusPending {
			rid, err := openReview(ctx, tx, id)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE review SET closed_by_void_at = $2 WHERE id = $1`, rid, now); err != nil {
				return err
			}
			reviewID = &rid
		}
		// Entries without a file have nothing to delete.
		if _, err := tx.Exec(ctx,
			`UPDATE contribution SET status = 'voided', voided_actor_kind = 'admin', voided_by_admin_id = $2,
			        void_reason_code = $3, void_reason_label = $4, void_reason_note = $5,
			        delete_after = CASE WHEN EXISTS (SELECT 1 FROM contribution_evidence_link WHERE contribution_id = $1)
			                            THEN $6::date END
			 WHERE id = $1`,
			id, adminID, code, label, note, s.today().AddDate(0, 0, keepAfterVoid)); err != nil {
			return err
		}
		if err := s.write(ctx, tx, revision{
			ContributionID: id, Kind: statusVoided, StatusAfter: statusVoided, ReviewID: reviewID, AdminID: adminID,
			ReasonCode: code, ReasonLabel: label, ReasonNote: note,
		}); err != nil {
			return err
		}
		if r.Status != statusApproved {
			return nil
		}
		return progress.Refresh(ctx, tx, memberID, r.Date.Year(), now)
	})
	if err != nil {
		return Decision{}, err
	}
	return Decision{ContributionID: id, Status: statusVoided, DecidedAt: now}, nil
}

// AdminViewURL returns a short link to any member's file. The audit row is
// written first, so there's never a link without a record of who asked.
func (s *Service) AdminViewURL(ctx context.Context, adminID, evidenceID string) (storage.Presigned, error) {
	if s.store == nil {
		return storage.Presigned{}, ErrStorageUnavailable
	}
	var key, memberID string
	err := s.db.QueryRow(ctx,
		`SELECT object_key, member_id FROM evidence
		 WHERE id = $1 AND deleted_at IS NULL AND uploaded_at IS NOT NULL AND object_key IS NOT NULL`, evidenceID).
		Scan(&key, &memberID)
	if errors.Is(err, pgx.ErrNoRows) {
		return storage.Presigned{}, ErrNotFound
	}
	if err != nil {
		return storage.Presigned{}, err
	}
	if _, err := s.db.Exec(ctx,
		`INSERT INTO audit_event (action, actor_kind, by_admin_id, subject_kind, subject_id, member_id, request_id)
		 VALUES ('evidence.viewed_by_admin', 'admin', $1, 'evidence', $2, $3, $4)`,
		adminID, evidenceID, memberID, nullable(httpx.RequestID(ctx))); err != nil {
		return storage.Presigned{}, err
	}
	return s.store.PresignGet(ctx, key, linkTTL)
}
