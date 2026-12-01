package dbtest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/dbtest"
	"github.com/koduj-dev/context-commander/migrations"
)

// Migrations 000055 (the sign-in method of a session) and 000056
// (passkeys) go up, down and up again, and a session that existed before
// 000055 is left without a method, so it does not pass for a person.
func TestSignInMethodAndPasskeysMigrations(t *testing.T) {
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
	exists := func(table string) bool {
		t.Helper()
		var ok bool
		if err := db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&ok)
		}); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	exec := func(sql string, args ...any) error {
		return db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		})
	}

	to(54)
	if err := exec(`INSERT INTO client_credentials (principal_id, client_type, token_hash, expires_at)
		VALUES ($1, 'session', 'x', now() + interval '12 hours')`, principalID); err != nil {
		t.Fatal(err)
	}
	to(56)
	var method *string
	if err := db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT signed_in_with FROM client_credentials WHERE principal_id = $1 AND client_type = 'session'`, principalID).Scan(&method)
	}); err != nil {
		t.Fatal(err)
	}
	if method != nil {
		t.Errorf("a session from before 000055 got method %q, want none", *method)
	}
	if !exists("passkeys") || !exists("passkey_ceremonies") {
		t.Fatal("000056 did not create its tables")
	}
	if err := exec(`INSERT INTO passkey_ceremonies (kind, session, expires_at) VALUES ('register', '{}', now())`); err == nil {
		t.Error("a registration ceremony without a principal was accepted")
	}

	to(54)
	if exists("passkeys") || exists("passkey_ceremonies") {
		t.Error("000056 down left its tables")
	}
	if err := exec(`SELECT signed_in_with FROM client_credentials`); err == nil {
		t.Error("000055 down left the column")
	}
	to(56)
	if !exists("passkeys") {
		t.Error("000056 did not come back up")
	}
}
