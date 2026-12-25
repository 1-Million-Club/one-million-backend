package adminauth

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Reviewer is one row of the reviewer list.
type Reviewer struct {
	Email      string
	Name       string
	Active     bool
	SignedInAt bool // whether their Google account is linked yet
	AddedAt    time.Time
}

// Errors from managing the list.
var (
	ErrAlreadyReviewer = errors.New("that email is already on the reviewer list")
	ErrNoSuchReviewer  = errors.New("no active reviewer with that email")
)

// AddReviewer puts an email on the list. They can sign in with the Google
// account for that email. Run from the command line, so the actor is system.
func AddReviewer(ctx context.Context, db *pgxpool.Pool, email, name string) error {
	addr, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil || addr.Name != "" {
		return fmt.Errorf("%q is not an email address", email)
	}
	email = strings.ToLower(addr.Address)
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("a name is required")
	}
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM admin_user WHERE lower(email) = $1)`, email).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrAlreadyReviewer
		}
		var id string
		if err := tx.QueryRow(ctx,
			`INSERT INTO admin_user (email, name) VALUES ($1, $2) RETURNING id`, email, name).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx,
			`INSERT INTO audit_event (action, actor_kind, subject_kind, subject_id) VALUES ('admin.added', 'system', 'admin_user', $1)`, id)
		return err
	})
}

// RemoveReviewer deactivates a reviewer and ends all their sessions, so the
// next request they make is refused.
func RemoveReviewer(ctx context.Context, db *pgxpool.Pool, email string) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx,
			`UPDATE admin_user SET active = false, deactivated_at = now(), deactivated_actor_kind = 'system'
			 WHERE lower(email) = lower($1) AND active RETURNING id`, strings.TrimSpace(email)).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSuchReviewer
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`UPDATE admin_session SET revoked_at = now(), revoke_reason = 'deactivated'
			 WHERE admin_user_id = $1 AND revoked_at IS NULL`, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO audit_event (action, actor_kind, subject_kind, subject_id) VALUES ('admin.deactivated', 'system', 'admin_user', $1)`, id)
		return err
	})
}

// ListReviewers returns everyone on the list, active first.
func ListReviewers(ctx context.Context, db *pgxpool.Pool) ([]Reviewer, error) {
	rows, err := db.Query(ctx,
		`SELECT email, name, active, google_sub IS NOT NULL, created_at FROM admin_user ORDER BY active DESC, lower(email)`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Reviewer, error) {
		var v Reviewer
		err := r.Scan(&v.Email, &v.Name, &v.Active, &v.SignedInAt, &v.AddedAt)
		return v, err
	})
}
