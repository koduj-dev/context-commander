package dbtest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/koduj-dev/context-commander/internal/crypto"
	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/dbtest"
	"github.com/koduj-dev/context-commander/internal/memories"
	"github.com/koduj-dev/context-commander/migrations"
)

// Migration 000053 (docs/adr/0045) on a database that already has memories:
// every superseded_by becomes an accepted supersession without a reason, the
// lineage reads it, cc_app loses DELETE, and going down and up again keeps
// the memories and gives kept versions' bytes back to the quota.
func TestMemoryLineageMigration(t *testing.T) {
	ctx := context.Background()
	dsns := dbtest.New(t)
	key, err := crypto.GenerateRootKeyBase64()
	if err != nil {
		t.Fatal(err)
	}
	svc := newServices(t, dsns.App, t.TempDir(), key)
	principalID, projectID := seedProject(t, dsns.Owner)
	old, err := svc.memories.Create(ctx, principalID, nil, projectID, memories.NewMemory{Title: "old"})
	if err != nil {
		t.Fatal(err)
	}
	repl, err := svc.memories.Create(ctx, principalID, nil, projectID, memories.NewMemory{Title: "replacement"})
	if err != nil {
		t.Fatal(err)
	}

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
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err }); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	count := func(sql string, args ...any) (n int64) {
		t.Helper()
		if err := db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql, args...).Scan(&n) }); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}

	// Back to the schema before 000053, and a replacement recorded the old
	// way: only a pointer.
	to(52)
	exec(`UPDATE memories SET status = 'superseded', superseded_by = $1 WHERE id = $2`, repl.ID, old.ID)
	to(53)

	if n := count(`SELECT count(*) FROM memory_supersessions WHERE old_memory = $1 AND new_memory = $2 AND status = 'accepted' AND ciphertext IS NULL AND decided_at IS NOT NULL`, old.ID, repl.ID); n != 1 {
		t.Fatalf("%d carried-over supersessions, want 1", n)
	}
	lin, err := svc.memories.Lineage(ctx, principalID, projectID, repl.ID)
	if err != nil || len(lin.Links) != 1 || lin.Links[0].Reason != "" || lin.Links[0].Old != old.ID || len(lin.Memories) != 2 {
		t.Fatalf("lineage of a carried-over replacement: %+v, %v", lin, err)
	}
	app, err := db.NewPool(ctx, dsns.App)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	err = db.WithPrincipal(ctx, app, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM memories WHERE id = $1`, repl.ID)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Errorf("cc_app deleting a memory after 000053: %v", err)
	}

	// An edit keeps a version; down gives its bytes back and up again
	// starts clean, with the memories untouched.
	used := func() int64 {
		return count(`SELECT COALESCE((SELECT s.used_bytes FROM namespace_storage s JOIN projects p ON p.namespace_id = s.namespace_id WHERE p.id = $1), 0)`, projectID)
	}
	before := used()
	title := "replacemenT"
	if _, err := svc.memories.Update(ctx, principalID, nil, projectID, repl.ID, memories.Update{ExpectedVersion: 1, Title: &title}); err != nil {
		t.Fatal(err)
	}
	if used() <= before {
		t.Fatal("the kept version was not counted")
	}
	to(52)
	if after := used(); after != before {
		t.Errorf("used %d after going down, want %d: the kept version's bytes were not given back", after, before)
	}
	to(53)
	got, err := svc.memories.Get(ctx, principalID, projectID, repl.ID)
	if err != nil || got.Title != "replacemenT" || got.Version != 2 {
		t.Errorf("the memory after down and up: %+v, %v", got, err)
	}
}
