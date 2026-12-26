package members

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/1-Million-Club/one-million-backend/internal/platform/httpx"
)

// ErrUsernameTaken is returned when another member has the username.
var ErrUsernameTaken = httpx.NewError(http.StatusConflict, "username_taken", "Someone already has that username")

const fieldUsername = "username"

// The same rule as the database's check on member.username.
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 -]{1,22}[A-Za-z0-9]$`)

// Profile is what a member sees about themselves.
type Profile struct {
	ID, Code, Name, Username string
	ShowRealName             bool
	AvatarSeed               string
	CohortYear               int
	IntakeLabel              *string
	TargetMonth              *time.Time
	Active                   bool
}

// DisplayName is what other members see: the username, or "Josiah K." if the
// member chose their real name. Never the full name (DB-34).
func DisplayName(name, username string, showReal bool) string {
	parts := strings.Fields(name)
	if !showReal || len(parts) == 0 {
		return username
	}
	if len(parts) == 1 {
		return parts[0]
	}
	initial, _ := utf8.DecodeRuneInString(parts[len(parts)-1])
	return parts[0] + " " + string(unicode.ToUpper(initial)) + "."
}

// Profile returns the member's profile.
func (s *Service) Profile(ctx context.Context, memberID string) (Profile, error) {
	p := Profile{ID: memberID}
	err := s.db.QueryRow(ctx,
		`SELECT m.code, m.name, m.username, m.show_real_name, m.avatar_seed, m.intake_label, m.target_month,
		        coalesce(max(c.year), m.intake_year), coalesce(bool_or(c.year = $2 AND p.status = 'active'), false)
		 FROM member m
		 LEFT JOIN membership_period p ON p.member_id = m.id
		 LEFT JOIN cohort c ON c.id = p.cohort_id
		 WHERE m.id = $1 GROUP BY m.id`, memberID, s.now().In(Accra).Year()).
		Scan(&p.Code, &p.Name, &p.Username, &p.ShowRealName, &p.AvatarSeed, &p.IntakeLabel, &p.TargetMonth, &p.CohortYear, &p.Active)
	return p, err
}

// UpdateProfile changes the username, the name display, or both. Nil leaves
// a setting alone.
func (s *Service) UpdateProfile(ctx context.Context, memberID string, username *string, showReal *bool) (Profile, error) {
	var newName string
	if username != nil {
		newName = strings.Join(strings.Fields(*username), " ")
		if !usernamePattern.MatchString(newName) {
			return Profile{}, httpx.Validation("Use 3 to 24 letters, numbers, spaces or hyphens",
				httpx.FieldError{Field: fieldUsername, Code: "bad_format"})
		}
		if blockedUsername(newName) {
			return Profile{}, httpx.Validation("Please choose another username",
				httpx.FieldError{Field: fieldUsername, Code: "not_allowed"})
		}
	}

	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var (
			oldName string
			oldReal bool
		)
		if err := tx.QueryRow(ctx, `SELECT username, show_real_name FROM member WHERE id = $1 FOR UPDATE`, memberID).
			Scan(&oldName, &oldReal); err != nil {
			return err
		}
		if username != nil && newName != oldName {
			if _, err := tx.Exec(ctx, `UPDATE member SET username = $2 WHERE id = $1`, memberID, newName); err != nil {
				var pg *pgconn.PgError
				if errors.As(err, &pg) && pg.ConstraintName == "member_username_key" {
					return ErrUsernameTaken
				}
				return err
			}
			if err := auditProfile(ctx, tx, memberID, "member.username_changed"); err != nil {
				return err
			}
		}
		if showReal != nil && *showReal != oldReal {
			if _, err := tx.Exec(ctx, `UPDATE member SET show_real_name = $2 WHERE id = $1`, memberID, *showReal); err != nil {
				return err
			}
			return auditProfile(ctx, tx, memberID, "member.real_name_choice_changed")
		}
		return nil
	})
	if err != nil {
		return Profile{}, err
	}
	return s.Profile(ctx, memberID)
}

// auditProfile records that a setting changed, not the old or new value:
// audit rows can't be edited, and usernames are personal.
func auditProfile(ctx context.Context, tx pgx.Tx, memberID, action string) error {
	_, err := tx.Exec(ctx,
		`INSERT INTO audit_event (action, actor_kind, by_member_id, subject_kind, subject_id, member_id, request_id)
		 VALUES ($1, 'member', $2::uuid, 'member', $2::text, $2::uuid, $3)`, action, memberID, httpx.RequestID(ctx))
	return err
}

// ShuffleAvatar picks a new random seed.
func (s *Service) ShuffleAvatar(ctx context.Context, memberID string) (string, error) {
	var seed string
	err := s.db.QueryRow(ctx,
		`UPDATE member SET avatar_seed = replace(gen_random_uuid()::text, '-', '') WHERE id = $1 RETURNING avatar_seed`, memberID).
		Scan(&seed)
	return seed, err
}
