package contributions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// row is a contribution as stored, for the write paths.
type row struct {
	Fields
	ID     string
	Status string
}

const dateLayout = "2006-01-02"

// lockRow loads and locks one of the member's contributions.
func lockRow(ctx context.Context, tx pgx.Tx, memberID, id string) (row, error) {
	var r row
	var inst, ref, note *string
	err := tx.QueryRow(ctx,
		`SELECT id, type, amount_minor, contribution_date, institution, reference, note, status
		 FROM contribution WHERE id = $1 AND member_id = $2 FOR UPDATE`, id, memberID).
		Scan(&r.ID, &r.Type, &r.AmountMinor, &r.Date, &inst, &ref, &note, &r.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return row{}, ErrNotFound
	}
	if err != nil {
		return row{}, err
	}
	r.Institution, r.Reference, r.Note = deref(inst), deref(ref), deref(note)
	return r, nil
}

// diff lists what changed as { "field": [before, after] }, in camelCase.
func diff(before, after Fields) map[string]any {
	out := map[string]any{}
	if before.Type != after.Type {
		out["type"] = []any{before.Type, after.Type}
	}
	if before.AmountMinor != after.AmountMinor {
		out["amountMinor"] = []any{before.AmountMinor, after.AmountMinor}
	}
	if !before.Date.Equal(after.Date) {
		out["contributionDate"] = []any{before.Date.Format(dateLayout), after.Date.Format(dateLayout)}
	}
	if before.Institution != after.Institution {
		out["institution"] = []any{before.Institution, after.Institution}
	}
	if before.Reference != after.Reference {
		out["reference"] = []any{before.Reference, after.Reference}
	}
	if before.Note != after.Note {
		out["note"] = []any{before.Note, after.Note}
	}
	return out
}

// revision is one contribution_revision row. Exactly one of MemberID and
// AdminID says who did it.
type revision struct {
	ContributionID                      string
	Kind                                string
	StatusAfter                         string
	ReviewID                            *int64
	Changes                             map[string]any
	MemberID, AdminID                   string
	ReasonCode, ReasonLabel, ReasonNote string
}

func (s *Service) write(ctx context.Context, tx pgx.Tx, r revision) error {
	if r.Changes == nil {
		r.Changes = map[string]any{}
	}
	body, err := json.Marshal(r.Changes)
	if err != nil {
		return err
	}
	actor := "member"
	if r.AdminID != "" {
		actor = "admin"
	}
	_, err = tx.Exec(ctx,
		`INSERT INTO contribution_revision (contribution_id, kind, status_after, review_id, changes, actor_kind,
		                                    by_member_id, by_admin_id, reason_code, reason_label, reason_note, created_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		r.ContributionID, r.Kind, r.StatusAfter, r.ReviewID, body, actor, nullable(r.MemberID), nullable(r.AdminID),
		nullable(r.ReasonCode), nullable(r.ReasonLabel), nullable(r.ReasonNote), s.now())
	return err
}

// revise writes one contribution_revision row by the member.
func (s *Service) revise(ctx context.Context, tx pgx.Tx, memberID, contributionID, kind, statusAfter string,
	reviewID *int64, changes map[string]any) error {
	return s.write(ctx, tx, revision{
		ContributionID: contributionID, Kind: kind, StatusAfter: statusAfter, ReviewID: reviewID, Changes: changes, MemberID: memberID,
	})
}

// openRound opens the next review round with the values as submitted, and
// stores a flag for each of the member's entries this one resembles.
func (s *Service) openRound(ctx context.Context, tx pgx.Tx, memberID, contributionID string, f Fields) (int64, error) {
	var round int
	if err := tx.QueryRow(ctx,
		`SELECT coalesce(max(round), 0) + 1 FROM review WHERE contribution_id = $1`, contributionID).Scan(&round); err != nil {
		return 0, err
	}
	var id int64
	if err := tx.QueryRow(ctx,
		`INSERT INTO review (contribution_id, round, submitted_at, submitted_type, submitted_amount_minor,
		                     submitted_currency_code, submitted_contribution_date, submitted_institution, submitted_reference)
		 VALUES ($1, $2, $3, $4, $5, 'GHS', $6, $7, $8) RETURNING id`,
		contributionID, round, s.now(), f.Type, f.AmountMinor, f.Date, nullable(f.Institution), nullable(f.Reference)).Scan(&id); err != nil {
		return 0, err
	}
	return id, s.flagDuplicates(ctx, tx, memberID, contributionID, id, f)
}

// normalizeReference compares references without case or spaces.
func normalizeReference(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, " ", ""))
}

// flagDuplicates finds the member's pending or approved entries with the
// same amount within 3 days either side, or the same reference (DB-16).
func (s *Service) flagDuplicates(ctx context.Context, tx pgx.Tx, memberID, contributionID string, reviewID int64, f Fields) error {
	from, to := f.Date.AddDate(0, 0, -duplicateDays), f.Date.AddDate(0, 0, duplicateDays)
	if _, err := tx.Exec(ctx,
		`INSERT INTO duplicate_flag (review_id, contribution_id, resembles_contribution_id, match_kind, created_at)
		 SELECT $1, $2, id, 'same_amount_near_date', $7 FROM contribution
		 WHERE member_id = $3 AND id <> $2 AND status IN ('pending', 'approved')
		   AND amount_minor = $4 AND contribution_date BETWEEN $5 AND $6
		 ON CONFLICT DO NOTHING`,
		reviewID, contributionID, memberID, f.AmountMinor, from, to, s.now()); err != nil {
		return err
	}
	ref := normalizeReference(f.Reference)
	if ref == "" {
		return nil
	}
	_, err := tx.Exec(ctx,
		`INSERT INTO duplicate_flag (review_id, contribution_id, resembles_contribution_id, match_kind, created_at)
		 SELECT $1, $2, id, 'same_reference', $5 FROM contribution
		 WHERE member_id = $3 AND id <> $2 AND status IN ('pending', 'approved')
		   AND reference IS NOT NULL AND lower(replace(reference, ' ', '')) = $4
		 ON CONFLICT DO NOTHING`,
		reviewID, contributionID, memberID, ref, s.now())
	return err
}

// deleteAfter is when an entry's files may go, for a withdrawal (DB-17).
func deleteAfterWithdrawal(today time.Time) time.Time { return today.AddDate(0, 0, 30) }
