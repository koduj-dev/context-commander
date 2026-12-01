package identity_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/dbtest"
	"github.com/koduj-dev/context-commander/internal/identity"
)

// holdTx runs fn in a transaction and keeps it open until release is
// closed, signalling ready once fn has run. The returned channel carries
// fn's or the commit's error.
func holdTx(ctx context.Context, pool *db.Pool, fn func(tx pgx.Tx) error, ready chan<- struct{}, release <-chan struct{}) <-chan error {
	done := make(chan error, 1)
	go func() {
		done <- db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
			if err := fn(tx); err != nil {
				close(ready)
				return err
			}
			close(ready)
			<-release
			return nil
		})
	}()
	return done
}

// A token issued while a revoke-everything reset runs does not survive it,
// whichever of the two gets there first (found in review of #88).
func TestIssuingAndRevokingDoNotRace(t *testing.T) {
	dsns := dbtest.New(t)
	ctx := context.Background()
	pool, err := db.NewPool(ctx, dsns.App)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := db.NewPool(ctx, dsns.Owner)
	if err != nil {
		t.Fatal(err)
	}
	store := identity.NewStore()

	setup := func(email string) (principal, user, token uuid.UUID) {
		t.Helper()
		principal = seedUserWithPassword(t, ctx, owner, email, "correct horse battery staple")
		err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
			p, err := store.GetPrincipal(ctx, tx, principal)
			if err != nil {
				return err
			}
			user = *p.UserID
			_, c, err := store.IssueToken(ctx, tx, principal, "cli", nil)
			token = c.ID
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return principal, user, token
	}
	active := func(principal uuid.UUID) int {
		t.Helper()
		var n int
		if err := db.WithoutPrincipal(ctx, owner, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*) FROM client_credentials WHERE principal_id = $1 AND revoked_at IS NULL`, principal).Scan(&n)
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	issue := func(principal uuid.UUID, issuer uuid.UUID) <-chan error {
		done := make(chan error, 1)
		go func() {
			done <- db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
				_, _, err := store.IssueTokenAs(ctx, tx, &issuer, principal, "cli", nil)
				return err
			})
		}()
		return done
	}
	stillWaiting := func(done <-chan error, what string) {
		t.Helper()
		select {
		case err := <-done:
			t.Fatalf("%s finished while the other held the lock: %v", what, err)
		case <-time.After(300 * time.Millisecond):
		}
	}

	t.Run("revoke first: the issue that was waiting is refused", func(t *testing.T) {
		principal, user, token := setup("race-a@example.test")
		ready, release := make(chan struct{}), make(chan struct{})
		revoked := holdTx(ctx, pool, func(tx pgx.Tx) error {
			_, err := store.RevokeUserCredentials(ctx, tx, user, nil)
			return err
		}, ready, release)
		<-ready
		issued := issue(principal, token)
		stillWaiting(issued, "issuing")
		close(release)
		if err := <-revoked; err != nil {
			t.Fatal(err)
		}
		if err := <-issued; !errors.Is(err, identity.ErrIssuerRevoked) {
			t.Errorf("issuing with a token revoked meanwhile: %v, want ErrIssuerRevoked", err)
		}
		if n := active(principal); n != 0 {
			t.Errorf("%d credentials survived the reset", n)
		}
	})

	t.Run("issue first: the reset that was waiting revokes the new token too", func(t *testing.T) {
		principal, user, token := setup("race-b@example.test")
		ready, release := make(chan struct{}), make(chan struct{})
		issued := holdTx(ctx, pool, func(tx pgx.Tx) error {
			_, _, err := store.IssueTokenAs(ctx, tx, &token, principal, "cli", nil)
			return err
		}, ready, release)
		<-ready
		revoked := make(chan error, 1)
		go func() {
			revoked <- db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
				_, err := store.RevokeUserCredentials(ctx, tx, user, nil)
				return err
			})
		}()
		stillWaiting(revoked, "revoking")
		close(release)
		if err := <-issued; err != nil {
			t.Fatal(err)
		}
		if err := <-revoked; err != nil {
			t.Fatal(err)
		}
		if n := active(principal); n != 0 {
			t.Errorf("%d credentials survived the reset, the token issued just before it among them", n)
		}
	})

	t.Run("a revoked or missing issuer is refused outright", func(t *testing.T) {
		principal, user, token := setup("race-c@example.test")
		if err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
			_, err := store.RevokeUserCredentials(ctx, tx, user, nil)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if err := <-issue(principal, token); !errors.Is(err, identity.ErrIssuerRevoked) {
			t.Errorf("revoked issuer: %v", err)
		}
		if err := <-issue(principal, uuid.New()); !errors.Is(err, identity.ErrIssuerRevoked) {
			t.Errorf("unknown issuer: %v", err)
		}
	})
}
