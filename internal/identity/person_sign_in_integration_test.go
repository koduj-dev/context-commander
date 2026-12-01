package identity_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/dbtest"
	"github.com/koduj-dev/context-commander/internal/identity"
)

// IsPersonSignedIn is the one check behind everything only a person in the
// interface may do (docs/adr/0046). It passes a session the person began
// themselves and nothing else: not a token, not a session exchanged for one,
// not a session from before methods were recorded, not someone else's.
func TestIsPersonSignedIn(t *testing.T) {
	dsns := dbtest.New(t)
	ctx := context.Background()
	pool, err := db.NewPool(ctx, dsns.Owner)
	if err != nil {
		t.Fatalf("connect as cc_owner: %v", err)
	}
	alice := seedUserWithPassword(t, ctx, pool, "isp-alice@example.test", "correct horse battery staple")
	bob := seedUserWithPassword(t, ctx, pool, "isp-bob@example.test", "correct horse battery staple")

	session := func(principal uuid.UUID, m identity.SignInMethod) *uuid.UUID {
		t.Helper()
		_, cred, err := identity.IssueSession(ctx, pool, principal, m)
		if err != nil {
			t.Fatalf("IssueSession(%s): %v", m, err)
		}
		if cred.SignedInWith != m {
			t.Errorf("SignedInWith = %q, want %q", cred.SignedInWith, m)
		}
		return &cred.ID
	}
	var token, legacy uuid.UUID
	err = db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
		_, cred, err := identity.NewStore().IssueToken(ctx, tx, alice, "cli", nil)
		if err != nil {
			return err
		}
		token = cred.ID
		// A session made before migration 000055 has no method.
		_, cred, err = identity.NewStore().IssueCredential(ctx, tx, alice, identity.SessionClientType, nil)
		legacy = cred.ID
		return err
	})
	if err != nil {
		t.Fatalf("seed credentials: %v", err)
	}

	cases := []struct {
		name   string
		client *uuid.UUID
		want   bool
	}{
		{"password", session(alice, identity.SignInPassword), true},
		{"passkey", session(alice, identity.SignInPasskey), true},
		{"ldap", session(alice, identity.SignInLDAP), true},
		{"oidc", session(alice, identity.SignInOIDC), true},
		{"setup", session(alice, identity.SignInSetup), true},
		{"a session from a token", session(alice, identity.SignInToken), false},
		{"a session from before methods were recorded", &legacy, false},
		{"a token", &token, false},
		{"no credential", nil, false},
		{"someone else's session", session(bob, identity.SignInPassword), false},
		{"a credential that does not exist", ptr(uuid.New()), false},
	}
	for _, c := range cases {
		err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
			got, err := identity.IsPersonSignedIn(ctx, tx, alice, c.client)
			if err != nil {
				return err
			}
			if got != c.want {
				t.Errorf("%s: IsPersonSignedIn = %v, want %v", c.name, got, c.want)
			}
			return nil
		})
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}

	t.Run("an unknown method is refused, not stored", func(t *testing.T) {
		if _, _, err := identity.IssueSession(ctx, pool, alice, identity.SignInMethod("magic")); err == nil {
			t.Error("IssueSession with an unknown method succeeded")
		}
	})

	t.Run("only a session can carry a method", func(t *testing.T) {
		err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE client_credentials SET signed_in_with = 'password' WHERE id = $1`, token)
			return err
		})
		if err == nil {
			t.Error("a token was given a sign-in method; the constraint is missing")
		}
	})
}

func ptr[T any](v T) *T { return &v }
