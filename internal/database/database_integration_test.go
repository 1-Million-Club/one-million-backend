package database_test

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1-Million-Club/one-million-backend/internal/config"
	"github.com/1-Million-Club/one-million-backend/internal/database"
)

const testDBName = "onemc_test"

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// setupTestDB creates a fresh test database, migrates it up, and returns a pool.
// It skips the test when no local Postgres is running (`make docker-up`).
func setupTestDB(t *testing.T) (*pgxpool.Pool, config.DBConfig) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping integration test")
	}

	port, err := strconv.Atoi(envOr("DB_PORT", "5491"))
	if err != nil {
		t.Fatalf("invalid DB_PORT: %v", err)
	}
	admin := config.DBConfig{
		Host:     envOr("DB_HOST", "localhost"),
		Port:     port,
		User:     envOr("DB_USER", "onemc_owner"),
		Password: envOr("DB_PASSWORD", "onemc_dev"),
		Name:     envOr("DB_NAME", "onemc"),
		SSLMode:  envOr("DB_SSLMODE", "disable"),
		MaxConns: 2, MinConns: 0, ConnMaxLifetime: time.Minute, AcquireTimeout: 5 * time.Second,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	adminPool, err := database.Connect(ctx, admin)
	if err != nil {
		t.Skipf("no local database (run `make docker-up`): %v", err)
	}
	_, _ = adminPool.Exec(ctx, "DROP DATABASE IF EXISTS "+testDBName+" WITH (FORCE)")
	if _, err := adminPool.Exec(ctx, "CREATE DATABASE "+testDBName); err != nil {
		adminPool.Close()
		t.Fatalf("creating test database: %v", err)
	}
	adminPool.Close()

	testCfg := admin
	testCfg.Name = testDBName
	testCfg.MaxConns = 4

	if err := database.Migrate(ctx, testCfg.DSN(), "up"); err != nil {
		t.Fatalf("migrating up: %v", err)
	}
	pool, err := database.Connect(ctx, testCfg)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		p, err := database.Connect(ctx, admin)
		if err != nil {
			return
		}
		defer p.Close()
		_, _ = p.Exec(ctx, "DROP DATABASE IF EXISTS "+testDBName+" WITH (FORCE)")
	})
	return pool, testCfg
}

func ctx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return c
}

var phoneSeq int

// newMember inserts a member with a unique phone and username.
func newMember(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	phoneSeq++
	var id string
	err := pool.QueryRow(ctx(t),
		`INSERT INTO member (name, phone, username, intake_year)
		 VALUES ($1, $2, $3, 2026) RETURNING id`,
		"Test Member", fmt.Sprintf("+23324%07d", phoneSeq), fmt.Sprintf("Steady Kente %d", phoneSeq),
	).Scan(&id)
	if err != nil {
		t.Fatalf("inserting member: %v", err)
	}
	return id
}

func newContribution(t *testing.T, pool *pgxpool.Pool, memberID string) string {
	t.Helper()
	return newContributionWithStatus(t, pool, memberID, "pending")
}

func newContributionWithStatus(t *testing.T, pool *pgxpool.Pool, memberID, status string) string {
	t.Helper()
	var id string
	err := pool.QueryRow(ctx(t),
		`INSERT INTO contribution (member_id, amount_minor, type, contribution_date, status, source)
		 VALUES ($1, 150000, 'savings', '2027-01-03', $2, 'app') RETURNING id`, memberID, status,
	).Scan(&id)
	if err != nil {
		t.Fatalf("inserting contribution: %v", err)
	}
	return id
}

func newImportRun(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(ctx(t),
		`INSERT INTO import_run (kind, file_sha256, is_dry_run, actor_kind)
		 VALUES ('backfill', '\x00', false, 'system') RETURNING id`,
	).Scan(&id)
	if err != nil {
		t.Fatalf("inserting import run: %v", err)
	}
	return id
}

func mustFail(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected an error containing %q, got none", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected an error containing %q, got: %v", want, err)
	}
}

func TestMigrate_DownAndUpAgain(t *testing.T) {
	pool, cfg := setupTestDB(t)
	pool.Close()

	for i := 0; i < 11; i++ {
		if err := database.Migrate(ctx(t), cfg.DSN(), "down"); err != nil {
			t.Fatalf("down step %d: %v", i+1, err)
		}
	}
	if err := database.Migrate(ctx(t), cfg.DSN(), "up"); err != nil {
		t.Fatalf("up after full down: %v", err)
	}
}

func TestMember_Rules(t *testing.T) {
	pool, _ := setupTestDB(t)
	id := newMember(t, pool)

	t.Run("member code is generated", func(t *testing.T) {
		var code string
		if err := pool.QueryRow(ctx(t), `SELECT code FROM member WHERE id = $1`, id).Scan(&code); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(code, "1MC-") || len(code) != 9 {
			t.Errorf("code = %q, want 1MC-NNNNN", code)
		}
	})

	t.Run("phone must be E.164", func(t *testing.T) {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO member (name, phone, username, intake_year) VALUES ('X', '0244000000', 'Some One', 2026)`)
		mustFail(t, err, "member_phone_check")
	})

	t.Run("username is unique regardless of case", func(t *testing.T) {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO member (name, phone, username, intake_year)
			 SELECT 'X', '+233249999999', upper(username), 2026 FROM member WHERE id = $1`, id)
		mustFail(t, err, "member_username_key")
	})

	t.Run("email is stored lowercase and checked", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE member SET email = 'Akua@Example.com' WHERE id = $1`, id)
		mustFail(t, err, "member_email_check")
		_, err = pool.Exec(ctx(t), `UPDATE member SET email = 'not-an-email' WHERE id = $1`, id)
		mustFail(t, err, "member_email_check")
		if _, err = pool.Exec(ctx(t), `UPDATE member SET email = 'akua@example.com' WHERE id = $1`, id); err != nil {
			t.Fatalf("valid email refused: %v", err)
		}
	})

	t.Run("target month is the 1st", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE member SET target_month = '2035-06-15' WHERE id = $1`, id)
		mustFail(t, err, "member_target_month_check")
		if _, err = pool.Exec(ctx(t), `UPDATE member SET target_month = '2035-06-01' WHERE id = $1`, id); err != nil {
			t.Fatalf("valid target month refused: %v", err)
		}
	})

	t.Run("every member gets their own avatar seed", func(t *testing.T) {
		other := newMember(t, pool)
		var a, b string
		if err := pool.QueryRow(ctx(t),
			`SELECT (SELECT avatar_seed FROM member WHERE id = $1), (SELECT avatar_seed FROM member WHERE id = $2)`,
			id, other).Scan(&a, &b); err != nil {
			t.Fatal(err)
		}
		if len(a) != 32 || a == b {
			t.Errorf("avatar seeds %q and %q, want two different 32-character seeds", a, b)
		}
	})

	t.Run("members are never deleted", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `DELETE FROM member WHERE id = $1`, id)
		mustFail(t, err, "cannot be deleted")
	})
}

func TestContribution_StatusMoves(t *testing.T) {
	pool, _ := setupTestDB(t)
	member := newMember(t, pool)

	tests := []struct {
		name    string
		path    []string // statuses applied in order after 'pending'
		wantErr string   // empty means every move must succeed
	}{
		{"pending to approved to withdrawn", []string{"approved", "withdrawn"}, ""},
		{"rejected then resubmitted then approved", []string{"rejected", "pending", "approved"}, ""},
		{"approved cannot go back to pending", []string{"approved", "pending"}, "cannot move from approved to pending"},
		{"withdrawn is final", []string{"withdrawn", "pending"}, "withdrawn contribution cannot change"},
		{"rejected cannot be withdrawn", []string{"rejected", "withdrawn"}, "cannot move from rejected to withdrawn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv := newContribution(t, pool, member)
			var err error
			for _, s := range tt.path {
				_, err = pool.Exec(ctx(t), `UPDATE contribution SET status = $1 WHERE id = $2`, s, inv)
				if err != nil {
					break
				}
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("expected success, got %v", err)
				}
				return
			}
			mustFail(t, err, tt.wantErr)
		})
	}

	t.Run("recorded entries move to pending, never straight to approved", func(t *testing.T) {
		c := newContributionWithStatus(t, pool, member, "recorded")
		_, err := pool.Exec(ctx(t), `UPDATE contribution SET status = 'approved' WHERE id = $1`, c)
		mustFail(t, err, "cannot move from recorded to approved")
		for _, s := range []string{"pending", "approved"} {
			if _, err := pool.Exec(ctx(t), `UPDATE contribution SET status = $1 WHERE id = $2`, s, c); err != nil {
				t.Fatalf("moving to %s: %v", s, err)
			}
		}
	})

	t.Run("a recorded entry can be edited and withdrawn", func(t *testing.T) {
		c := newContributionWithStatus(t, pool, member, "recorded")
		if _, err := pool.Exec(ctx(t), `UPDATE contribution SET amount_minor = 99900 WHERE id = $1`, c); err != nil {
			t.Fatalf("editing: %v", err)
		}
		if _, err := pool.Exec(ctx(t), `UPDATE contribution SET status = 'withdrawn' WHERE id = $1`, c); err != nil {
			t.Fatalf("withdrawing: %v", err)
		}
	})

	t.Run("only backfill may leave the type unspecified", func(t *testing.T) {
		c := newContribution(t, pool, member)
		_, err := pool.Exec(ctx(t), `UPDATE contribution SET type = 'unspecified' WHERE id = $1`, c)
		mustFail(t, err, "contribution_type_source_check")
		_, err = pool.Exec(ctx(t), `UPDATE contribution SET type = 'crypto' WHERE id = $1`, c)
		mustFail(t, err, "contribution_type_check")
	})

	t.Run("a void needs a reason and an actor", func(t *testing.T) {
		inv := newContribution(t, pool, member)
		_, err := pool.Exec(ctx(t), `UPDATE contribution SET status = 'voided' WHERE id = $1`, inv)
		mustFail(t, err, "contribution_void_check")
	})

	t.Run("the member never changes", func(t *testing.T) {
		inv := newContribution(t, pool, member)
		other := newMember(t, pool)
		_, err := pool.Exec(ctx(t), `UPDATE contribution SET member_id = $1 WHERE id = $2`, other, inv)
		mustFail(t, err, "are fixed")
	})

	t.Run("contributions are never deleted", func(t *testing.T) {
		inv := newContribution(t, pool, member)
		_, err := pool.Exec(ctx(t), `DELETE FROM contribution WHERE id = $1`, inv)
		mustFail(t, err, "cannot be deleted")
	})
}

func TestContribution_Backfill(t *testing.T) {
	pool, _ := setupTestDB(t)
	member := newMember(t, pool)
	run := newImportRun(t, pool)

	insert := func(month string) error {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO contribution (member_id, amount_minor, type, contribution_date, status, source, import_run_id, backfill_month)
			 VALUES ($1, 150000, 'unspecified', $2::date + 14, 'approved', 'backfill', $3, $2::date)`, member, month, run)
		return err
	}

	if err := insert("2026-03-01"); err != nil {
		t.Fatalf("first backfill row: %v", err)
	}
	t.Run("one entry per member per month", func(t *testing.T) {
		mustFail(t, insert("2026-03-01"), "contribution_member_backfill_month_key")
	})
	t.Run("backfill month is the 1st", func(t *testing.T) {
		mustFail(t, insert("2026-04-02"), "contribution_backfill_month_check")
	})
	t.Run("app entries carry no import run", func(t *testing.T) {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO contribution (member_id, amount_minor, type, contribution_date, status, source, import_run_id)
			 VALUES ($1, 1000, 'savings', '2027-01-01', 'pending', 'app', $2)`, member, run)
		mustFail(t, err, "contribution_backfill_run_check")
	})
}

func TestInsertOnly_RevisionsAndAudit(t *testing.T) {
	pool, _ := setupTestDB(t)
	member := newMember(t, pool)
	inv := newContribution(t, pool, member)

	var revID int64
	err := pool.QueryRow(ctx(t),
		`INSERT INTO contribution_revision (contribution_id, kind, status_after, changes, actor_kind, by_member_id, reason_note)
		 VALUES ($1, 'submitted', 'pending', '{"note": ["", "my note"]}', 'member', $2, 'private')
		 RETURNING id`, inv, member).Scan(&revID)
	if err != nil {
		t.Fatalf("inserting revision: %v", err)
	}

	t.Run("revision update refused", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE contribution_revision SET kind = 'approved' WHERE id = $1`, revID)
		mustFail(t, err, "insert-only")
	})
	t.Run("revision delete refused", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `DELETE FROM contribution_revision WHERE id = $1`, revID)
		mustFail(t, err, "insert-only")
	})
	t.Run("actor must match its column", func(t *testing.T) {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO contribution_revision (contribution_id, kind, status_after, actor_kind)
			 VALUES ($1, 'approved', 'approved', 'admin')`, inv)
		mustFail(t, err, "contribution_revision_actor_check")
	})
	t.Run("audit update refused", func(t *testing.T) {
		var auditID int64
		err := pool.QueryRow(ctx(t),
			`INSERT INTO audit_event (action, actor_kind, subject_kind, subject_id, member_id)
			 VALUES ('member.username_changed', 'member', 'member', $1::text, $1::uuid) RETURNING id`, member).Scan(&auditID)
		mustFail(t, err, "audit_event_actor_check") // member actor without by_member_id

		err = pool.QueryRow(ctx(t),
			`INSERT INTO audit_event (action, actor_kind, by_member_id, subject_kind, subject_id, member_id)
			 VALUES ('member.username_changed', 'member', $1::uuid, 'member', $1::text, $1::uuid) RETURNING id`, member).Scan(&auditID)
		if err != nil {
			t.Fatalf("inserting audit event: %v", err)
		}
		_, err = pool.Exec(ctx(t), `UPDATE audit_event SET action = 'member.erased' WHERE id = $1`, auditID)
		mustFail(t, err, "insert-only")
	})

	t.Run("erasure may clear personal fields", func(t *testing.T) {
		tx, err := pool.Begin(ctx(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx(t)) }()
		if _, err := tx.Exec(ctx(t), `SELECT set_config('onemc.erasure', 'on', true)`); err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx(t),
			`UPDATE contribution_revision SET reason_note = NULL, changes = changes - 'note' WHERE id = $1`, revID)
		if err != nil {
			t.Fatalf("erasure update refused: %v", err)
		}
	})
}

func TestMembershipPeriod_EndedIsFinal(t *testing.T) {
	pool, _ := setupTestDB(t)
	member := newMember(t, pool)

	var cohort string
	if err := pool.QueryRow(ctx(t),
		`INSERT INTO cohort (year, name, starts_on) VALUES (2027, 'Cohort 2027', '2027-01-01') RETURNING id`,
	).Scan(&cohort); err != nil {
		t.Fatal(err)
	}
	var mp int64
	if err := pool.QueryRow(ctx(t),
		`INSERT INTO membership_period (member_id, cohort_id) VALUES ($1, $2) RETURNING id`, member, cohort,
	).Scan(&mp); err != nil {
		t.Fatal(err)
	}

	_, err := pool.Exec(ctx(t),
		`UPDATE membership_period SET status = 'ended', ended_at = now(), ended_actor_kind = 'system',
		 ended_reason_code = 'left' WHERE id = $1`, mp)
	if err != nil {
		t.Fatalf("ending membership: %v", err)
	}

	_, err = pool.Exec(ctx(t), `UPDATE membership_period SET status = 'active', ended_at = NULL,
		ended_actor_kind = NULL, ended_reason_code = NULL WHERE id = $1`, mp)
	mustFail(t, err, "ended membership cannot change")

	_, err = pool.Exec(ctx(t), `INSERT INTO membership_period (member_id, cohort_id) VALUES ($1, $2)`, member, cohort)
	mustFail(t, err, "membership_period_member_cohort_key")
}

func TestAuthTables_Rules(t *testing.T) {
	pool, _ := setupTestDB(t)
	member := newMember(t, pool)

	t.Run("a found request has a channel, an unknown one doesn't", func(t *testing.T) {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO otp_request (phone, found, ip_hash, channel) VALUES ('+233240000000', true, '\x01', NULL)`)
		mustFail(t, err, "otp_request_found_channel_check")
	})

	var challenge int64
	if err := pool.QueryRow(ctx(t),
		`INSERT INTO otp_challenge (member_id, phone, channel, code_hash, expires_at)
		 VALUES ($1, '+233240000001', 'sms', '\x02', now() + interval '5 minutes') RETURNING id`, member,
	).Scan(&challenge); err != nil {
		t.Fatal(err)
	}

	t.Run("attempts stop at 5 and never go down", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE otp_challenge SET attempts = 6 WHERE id = $1`, challenge)
		mustFail(t, err, "otp_challenge_attempts_check")
		if _, err = pool.Exec(ctx(t), `UPDATE otp_challenge SET attempts = 2 WHERE id = $1`, challenge); err != nil {
			t.Fatal(err)
		}
		_, err = pool.Exec(ctx(t), `UPDATE otp_challenge SET attempts = 1 WHERE id = $1`, challenge)
		mustFail(t, err, "never go down")
	})

	t.Run("a code is consumed once and its hash never changes", func(t *testing.T) {
		if _, err := pool.Exec(ctx(t), `UPDATE otp_challenge SET consumed_at = now() WHERE id = $1`, challenge); err != nil {
			t.Fatal(err)
		}
		_, err := pool.Exec(ctx(t), `UPDATE otp_challenge SET consumed_at = now() + interval '1 second' WHERE id = $1`, challenge)
		mustFail(t, err, "set once")
		_, err = pool.Exec(ctx(t), `UPDATE otp_challenge SET code_hash = '\x03' WHERE id = $1`, challenge)
		mustFail(t, err, "only attempts")
	})

	var session int64
	if err := pool.QueryRow(ctx(t),
		`INSERT INTO member_session (member_id, expires_at) VALUES ($1, now() + interval '5 days') RETURNING id`, member,
	).Scan(&session); err != nil {
		t.Fatal(err)
	}

	t.Run("a session's expiry never moves", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE member_session SET expires_at = expires_at + interval '1 day' WHERE id = $1`, session)
		mustFail(t, err, "are fixed")
	})

	t.Run("a revoked session stays revoked and is never deleted", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE member_session SET revoked_at = now() WHERE id = $1`, session)
		mustFail(t, err, "member_session_revoked_check")
		if _, err = pool.Exec(ctx(t),
			`UPDATE member_session SET revoked_at = now(), revoke_reason = 'logout' WHERE id = $1`, session); err != nil {
			t.Fatal(err)
		}
		_, err = pool.Exec(ctx(t), `UPDATE member_session SET revoked_at = NULL, revoke_reason = NULL WHERE id = $1`, session)
		mustFail(t, err, "stays revoked")
		_, err = pool.Exec(ctx(t), `DELETE FROM member_session WHERE id = $1`, session)
		mustFail(t, err, "cannot be deleted")
	})

	t.Run("a used refresh token stays used", func(t *testing.T) {
		var tok int64
		if err := pool.QueryRow(ctx(t),
			`INSERT INTO refresh_token (session_id, token_hash) VALUES ($1, '\x04') RETURNING id`, session,
		).Scan(&tok); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx(t), `UPDATE refresh_token SET used_at = now() WHERE id = $1`, tok); err != nil {
			t.Fatal(err)
		}
		_, err := pool.Exec(ctx(t), `UPDATE refresh_token SET used_at = NULL WHERE id = $1`, tok)
		mustFail(t, err, "stays used")
	})
}

func TestAdminSession_Rules(t *testing.T) {
	pool, _ := setupTestDB(t)
	var admin string
	if err := pool.QueryRow(ctx(t),
		`INSERT INTO admin_user (email, name) VALUES ('reviewer@example.com', 'Test Reviewer') RETURNING id`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	var session int64
	if err := pool.QueryRow(ctx(t),
		`INSERT INTO admin_session (admin_user_id, token_hash, ip_hash, user_agent_hash, expires_at)
		 VALUES ($1, '\x01', '\x02', '\x03', now() + interval '8 hours') RETURNING id`, admin).Scan(&session); err != nil {
		t.Fatal(err)
	}

	t.Run("the 8-hour end and the sign-in fingerprint never change", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE admin_session SET expires_at = expires_at + interval '1 hour' WHERE id = $1`, session)
		mustFail(t, err, "only last_seen_at")
		_, err = pool.Exec(ctx(t), `UPDATE admin_session SET ip_hash = '\x09' WHERE id = $1`, session)
		mustFail(t, err, "only last_seen_at")
		if _, err = pool.Exec(ctx(t), `UPDATE admin_session SET last_seen_at = now() WHERE id = $1`, session); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a revoked session stays revoked and is never deleted", func(t *testing.T) {
		if _, err := pool.Exec(ctx(t),
			`UPDATE admin_session SET revoked_at = now(), revoke_reason = 'idle' WHERE id = $1`, session); err != nil {
			t.Fatal(err)
		}
		_, err := pool.Exec(ctx(t), `UPDATE admin_session SET revoked_at = NULL, revoke_reason = NULL WHERE id = $1`, session)
		mustFail(t, err, "stays revoked")
		_, err = pool.Exec(ctx(t), `DELETE FROM admin_session WHERE id = $1`, session)
		mustFail(t, err, "cannot be deleted")
	})
}

func TestTargetChange_Rules(t *testing.T) {
	pool, _ := setupTestDB(t)
	member := newMember(t, pool)
	insert := func(kind string, old, next any, year int) error {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO target_change (member_id, kind, old_month, new_month, change_year, actor_kind, by_member_id)
			 VALUES ($1, $2, $3, $4, $5, 'member', $1)`, member, kind, old, next, year)
		return err
	}

	t.Run("months are the 1st", func(t *testing.T) {
		mustFail(t, insert("first_set", nil, "2040-06-15", 2027), "target_change_new_month_check")
	})

	t.Run("only a first set has no old month", func(t *testing.T) {
		mustFail(t, insert("change", nil, "2040-06-01", 2027), "target_change_first_set_check")
		mustFail(t, insert("first_set", "2040-01-01", "2040-06-01", 2027), "target_change_first_set_check")
	})

	t.Run("a member changes it once a year", func(t *testing.T) {
		if err := insert("first_set", nil, "2040-06-01", 2027); err != nil {
			t.Fatal(err)
		}
		if err := insert("change", "2040-06-01", "2041-06-01", 2027); err != nil {
			t.Fatal(err)
		}
		mustFail(t, insert("change", "2041-06-01", "2042-06-01", 2027), "target_change_once_a_year")
		if err := insert("change", "2041-06-01", "2042-06-01", 2028); err != nil {
			t.Fatalf("next year's change: %v", err)
		}
	})

	t.Run("the log is insert-only", func(t *testing.T) {
		_, err := pool.Exec(ctx(t), `UPDATE target_change SET new_month = '2050-01-01' WHERE member_id = $1`, member)
		mustFail(t, err, "insert-only")
		_, err = pool.Exec(ctx(t), `DELETE FROM target_change WHERE member_id = $1`, member)
		mustFail(t, err, "insert-only")
	})
}

func TestEvidenceAndReview_Rules(t *testing.T) {
	pool, _ := setupTestDB(t)
	alice, bob := newMember(t, pool), newMember(t, pool)
	newEvidence := func(member string, hash byte) string {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx(t),
			`INSERT INTO evidence (member_id, mime_type, size_bytes, sha256) VALUES ($1, 'image/jpeg', 1000, $2) RETURNING id`,
			member, append(make([]byte, 31), hash)).Scan(&id); err != nil {
			t.Fatalf("inserting evidence: %v", err)
		}
		return id
	}
	link := func(contribution, evidence, member string) error {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO contribution_evidence_link (contribution_id, evidence_id, member_id, actor_kind, by_member_id)
			 VALUES ($1, $2, $3, 'member', $3)`, contribution, evidence, member)
		return err
	}

	t.Run("the same member can't upload the same file twice", func(t *testing.T) {
		newEvidence(alice, 1)
		_, err := pool.Exec(ctx(t),
			`INSERT INTO evidence (member_id, mime_type, size_bytes, sha256) VALUES ($1, 'image/png', 5, $2)`,
			alice, append(make([]byte, 31), 1))
		mustFail(t, err, "evidence_member_sha256_key")
		newEvidence(bob, 1) // another member's identical file is fine
	})

	t.Run("a file can't prove another member's contribution", func(t *testing.T) {
		bobsFile := newEvidence(bob, 2)
		alicesEntry := newContribution(t, pool, alice)
		mustFail(t, link(alicesEntry, bobsFile, alice), "contribution_evidence_link_evidence_fkey")
		mustFail(t, link(alicesEntry, bobsFile, bob), "contribution_evidence_link_contribution_fkey")
	})

	t.Run("a replaced file stays replaced", func(t *testing.T) {
		file, entry := newEvidence(alice, 3), newContribution(t, pool, alice)
		if err := link(entry, file, alice); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx(t), `UPDATE contribution_evidence_link SET is_current = false WHERE evidence_id = $1`, file); err != nil {
			t.Fatal(err)
		}
		_, err := pool.Exec(ctx(t), `UPDATE contribution_evidence_link SET is_current = true WHERE evidence_id = $1`, file)
		mustFail(t, err, "stays replaced")
	})

	openRound := func(entry string, round int) (int64, error) {
		var id int64
		err := pool.QueryRow(ctx(t),
			`INSERT INTO review (contribution_id, round, submitted_type, submitted_amount_minor, submitted_currency_code, submitted_contribution_date)
			 VALUES ($1, $2, 'savings', 150000, 'GHS', '2027-01-03') RETURNING id`, entry, round).Scan(&id)
		return id, err
	}

	t.Run("one open round per contribution", func(t *testing.T) {
		entry := newContribution(t, pool, alice)
		if _, err := openRound(entry, 1); err != nil {
			t.Fatal(err)
		}
		_, err := openRound(entry, 2)
		mustFail(t, err, "review_open_key")
	})

	t.Run("a rejection needs a reason, and a closed round is fixed", func(t *testing.T) {
		var admin string
		if err := pool.QueryRow(ctx(t),
			`INSERT INTO admin_user (email, name) VALUES ('rules@example.com', 'Rules Reviewer') RETURNING id`).Scan(&admin); err != nil {
			t.Fatal(err)
		}
		round, err := openRound(newContribution(t, pool, alice), 1)
		if err != nil {
			t.Fatal(err)
		}
		_, err = pool.Exec(ctx(t),
			`UPDATE review SET decision = 'rejected', decided_at = now(), decided_by_admin_id = $2 WHERE id = $1`, round, admin)
		mustFail(t, err, "review_reason_check")
		if _, err = pool.Exec(ctx(t),
			`UPDATE review SET decision = 'rejected', decided_at = now(), decided_by_admin_id = $2, reason_code = 'unreadable' WHERE id = $1`,
			round, admin); err != nil {
			t.Fatal(err)
		}
		_, err = pool.Exec(ctx(t), `UPDATE review SET reason_code = 'duplicate' WHERE id = $1`, round)
		mustFail(t, err, "closed round")
	})

	t.Run("one idempotency key per sender and route", func(t *testing.T) {
		insert := func(member string) error {
			_, err := pool.Exec(ctx(t),
				`INSERT INTO idempotency_record (key, actor_kind, by_member_id, route, request_hash)
				 VALUES ('0193f0a0-0000-7000-8000-0000000000aa', 'member', $1, 'POST /contributions', '\x01')`, member)
			return err
		}
		if err := insert(alice); err != nil {
			t.Fatal(err)
		}
		mustFail(t, insert(alice), "idempotency_record_key")
		if err := insert(bob); err != nil {
			t.Errorf("another member's same key: %v", err)
		}
	})
}
