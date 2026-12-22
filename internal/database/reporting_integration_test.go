package database_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// asRole runs fn in a transaction with SET LOCAL ROLE, so the checks see
// exactly what that login can see.
func asRole(t *testing.T, pool *pgxpool.Pool, role string, fn func(tx pgx.Tx) error) error {
	t.Helper()
	c := ctx(t)
	tx, err := pool.Begin(c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(c, "SET LOCAL ROLE "+role); err != nil {
		t.Fatal(err)
	}
	return fn(tx)
}

func columns(t *testing.T, pool *pgxpool.Pool, schema, view string) map[string]bool {
	t.Helper()
	rows, err := pool.Query(ctx(t),
		`SELECT column_name FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2`,
		schema, view)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		out[c] = true
	}
	return out
}

func TestReporting(t *testing.T) {
	pool, _ := setupTestDB(t)
	member := newMember(t, pool)
	inv := newContribution(t, pool, member)
	if _, err := pool.Exec(ctx(t), `UPDATE contribution SET status = 'approved' WHERE id = $1`, inv); err != nil {
		t.Fatal(err)
	}

	t.Run("metabase login can't read tables", func(t *testing.T) {
		err := asRole(t, pool, "onemc_metabase", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(t), `SELECT phone FROM public.member`)
			return err
		})
		mustFail(t, err, "permission denied")
	})

	t.Run("metabase login reads reporting views", func(t *testing.T) {
		err := asRole(t, pool, "onemc_metabase", func(tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx(t), `SELECT count(*) FROM reporting.contributions`).Scan(&n); err != nil {
				return err
			}
			if n != 1 {
				t.Errorf("contributions visible = %d, want 1", n)
			}
			var ghs float64
			if err := tx.QueryRow(ctx(t), `SELECT approved_ghs FROM reporting.monthly_totals`).Scan(&ghs); err != nil {
				return err
			}
			if ghs != 1500 {
				t.Errorf("approved_ghs = %v, want 1500", ghs)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})

	t.Run("metabase login can't see names", func(t *testing.T) {
		err := asRole(t, pool, "onemc_metabase", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(t), `SELECT * FROM reporting_named.members`)
			return err
		})
		mustFail(t, err, "permission denied")
	})

	t.Run("named login sees names but not plain tables", func(t *testing.T) {
		err := asRole(t, pool, "onemc_metabase_named", func(tx pgx.Tx) error {
			var name string
			return tx.QueryRow(ctx(t), `SELECT member_name FROM reporting_named.members`).Scan(&name)
		})
		if err != nil {
			t.Fatalf("named view: %v", err)
		}
		err = asRole(t, pool, "onemc_metabase_named", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(t), `SELECT * FROM public.contribution`)
			return err
		})
		mustFail(t, err, "permission denied")
	})

	t.Run("recorded entries count for the member, not the leaderboard", func(t *testing.T) {
		newContributionWithStatus(t, pool, member, "recorded")
		var counted, recorded, approved float64
		err := pool.QueryRow(ctx(t),
			`SELECT counted_ghs, recorded_ghs, approved_ghs FROM reporting.monthly_totals`).Scan(&counted, &recorded, &approved)
		if err != nil {
			t.Fatal(err)
		}
		if counted != 3000 || recorded != 1500 || approved != 1500 {
			t.Errorf("counted, recorded, approved = %v, %v, %v; want 3000, 1500, 1500", counted, recorded, approved)
		}
	})

	t.Run("claim disputes are for the named login only", func(t *testing.T) {
		_, err := pool.Exec(ctx(t),
			`INSERT INTO audit_event (action, actor_kind, subject_kind, subject_id, member_id)
			 VALUES ('member.claim_disputed', 'system', 'member', $1::text, $1::uuid)`, member)
		if err != nil {
			t.Fatal(err)
		}
		err = asRole(t, pool, "onemc_metabase_named", func(tx pgx.Tx) error {
			var name string
			return tx.QueryRow(ctx(t), `SELECT member_name FROM reporting_named.claim_disputes`).Scan(&name)
		})
		if err != nil {
			t.Fatalf("named login: %v", err)
		}
		err = asRole(t, pool, "onemc_metabase", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx(t), `SELECT * FROM reporting_named.claim_disputes`)
			return err
		})
		mustFail(t, err, "permission denied")
	})

	t.Run("no personal columns in any view", func(t *testing.T) {
		banned := []string{"phone", "email", "reference", "note", "name", "void_reason_note"}
		for _, view := range []string{"members", "contributions", "monthly_totals"} {
			cols := columns(t, pool, "reporting", view)
			for _, b := range banned {
				if cols[b] {
					t.Errorf("reporting.%s exposes %s", view, b)
				}
			}
			named := columns(t, pool, "reporting_named", view)
			for _, b := range []string{"phone", "email", "reference", "note"} {
				if named[b] {
					t.Errorf("reporting_named.%s exposes %s", view, b)
				}
			}
		}
	})
}
