package dbtest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/dbtest"
	"github.com/koduj-dev/context-commander/migrations"
)

// Migration 000054 revokes what the open token endpoints could have minted —
// a session without the sign-in lifetime, an "agent" without a name, a case
// variant of either — and leaves real sessions, personal agents and plain
// tokens alone.
func TestReservedClientTypesMigration(t *testing.T) {
	ctx := context.Background()
	dsns := dbtest.New(t)
	principalID, _ := seedProject(t, dsns.Owner)
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, dsns.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.Close() }()
	to := func(v uint) {
		t.Helper()
		if err := m.Migrate(v); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			t.Fatalf("migrate to %d: %v", v, err)
		}
	}
	owner, err := db.NewPool(ctx, dsns.Owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(owner.Close)

	to(53)
	rows := map[string]struct {
		sql     string
		revoked bool
	}{
		"forged session, no expiry":   {`(id, principal_id, client_type, token_hash) VALUES ($1, $2, 'session', 'x')`, true},
		"forged session, a year":      {`(id, principal_id, client_type, token_hash, expires_at) VALUES ($1, $2, 'session', 'x', now() + interval '1 year')`, true},
		"real session":                {`(id, principal_id, client_type, token_hash, expires_at) VALUES ($1, $2, 'session', 'x', now() + interval '12 hours')`, false},
		"forged agent":                {`(id, principal_id, client_type, token_hash) VALUES ($1, $2, 'agent', 'x')`, true},
		"personal agent":              {`(id, principal_id, client_type, token_hash, agent_name) VALUES ($1, $2, 'agent', 'x', 'claude')`, false},
		"case variant":                {`(id, principal_id, client_type, token_hash) VALUES ($1, $2, 'Session', 'x')`, true},
		"plain token, never expiring": {`(id, principal_id, client_type, token_hash) VALUES ($1, $2, 'claude-code', 'x')`, false},
	}
	ids := map[string]uuid.UUID{}
	err = db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error {
		for name, r := range rows {
			ids[name] = uuid.New()
			if _, err := tx.Exec(ctx, `INSERT INTO client_credentials `+r.sql, ids[name], principalID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	to(54)
	for name, r := range rows {
		var revoked bool
		if err := db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM client_credentials WHERE id = $1`, ids[name]).Scan(&revoked)
		}); err != nil {
			t.Fatal(err)
		}
		if revoked != r.revoked {
			t.Errorf("%s: revoked = %v, want %v", name, revoked, r.revoked)
		}
	}
}
