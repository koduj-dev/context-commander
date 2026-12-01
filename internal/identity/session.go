package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
)

// ErrInvalidCredentials is what every failed sign-in returns, whatever
// actually went wrong: no such email, no local password, wrong password, or a
// user with no principal. The caller cannot tell them apart because the
// person presenting a guess must not be able to either — "no account with
// that email" is an answer to a question an attacker is asking, and answering
// it turns the login form into an account directory.
var ErrInvalidCredentials = errors.New("identity: invalid credentials")

// SessionLifetime bounds how long a browser session stays valid without
// signing in again. Twelve hours is a working day: long enough that nobody is
// re-authenticating over lunch, short enough that a session left open on a
// machine someone no longer has is not still valid next week.
//
// It is an absolute expiry, not an idle timeout. An idle timeout needs a
// write on every request to be honest about what "idle" means, and
// last_used_at is already written best-effort — which is the right trade for
// telling a person where they are signed in, and the wrong one for deciding
// whether a credential is still valid.
const SessionLifetime = 12 * time.Hour

// AuthenticatePassword verifies an email and password and returns the
// principal that acts for that person.
//
// Every failure path costs an argon2id verification, including the ones where
// no hash was found. Without that, the response time tells an unauthenticated
// caller whether an email has an account here — an enumeration oracle that a
// rate limit slows but does not remove.
func AuthenticatePassword(ctx context.Context, pool *db.Pool, email, password string) (Principal, error) {
	store := NewStore()

	var (
		principal Principal
		hash      string
		found     bool
	)
	// WithoutPrincipal by necessity: there is no principal yet — establishing
	// one is what this function does. These tables carry no RLS for exactly
	// this reason (migrations/000025).
	err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
		user, err := store.GetUserByEmail(ctx, tx, email)
		if errors.Is(err, ErrNotFound) {
			return nil // found stays false; the decoy runs below
		}
		if err != nil {
			return err
		}

		hash, err = store.GetPasswordHash(ctx, tx, user.ID)
		if errors.Is(err, ErrNoLocalPassword) {
			return nil
		}
		if err != nil {
			return err
		}

		principal, err = store.PrincipalForUser(ctx, tx, user.ID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return nil
	})
	if err != nil {
		return Principal{}, fmt.Errorf("identity: authenticate password: %w", err)
	}

	if !found {
		VerifyAgainstDecoy(password)
		return Principal{}, ErrInvalidCredentials
	}
	if !VerifyPassword(password, hash) {
		return Principal{}, ErrInvalidCredentials
	}
	return principal, nil
}

// SignInMethod is how a browser session began (docs/adr/0046).
type SignInMethod string

const (
	SignInPassword SignInMethod = "password"
	SignInPasskey  SignInMethod = "passkey"
	SignInLDAP     SignInMethod = "ldap"
	SignInOIDC     SignInMethod = "oidc"
	// SignInSetup is the first administrator's session from first-run
	// setup, which chose the password a moment ago.
	SignInSetup SignInMethod = "setup"
	// SignInToken is a session exchanged for a person's own access token.
	// It works like any other session, except that it does not prove a
	// person: whoever holds the token, an agent included, can make one.
	SignInToken SignInMethod = "token"
)

// ProvesPerson reports whether a session begun this way shows that the
// person themselves signed in, rather than something holding their token.
// The empty method, a session from before methods were recorded, does not.
func (m SignInMethod) ProvesPerson() bool {
	switch m {
	case SignInPassword, SignInPasskey, SignInLDAP, SignInOIDC, SignInSetup:
		return true
	}
	return false
}

// IssueSession creates a browser session and returns its token exactly once,
// to be set as an HttpOnly cookie and never handed to JavaScript
// (docs/adr/0019).
//
// It is an ordinary client_credentials row — see SessionClientType — so it is
// verified by Authenticate, revoked by RevokeCredentialByID, expired by
// ClientCredential.Active and rate-limited by the limiter already keyed on
// credential id. Nothing here re-implements any of those.
func IssueSession(ctx context.Context, pool *db.Pool, principalID uuid.UUID, method SignInMethod) (token string, cred ClientCredential, err error) {
	return issueSession(ctx, pool, principalID, method, nil)
}

// IssueSessionFromToken is IssueSession for a token exchange: the token,
// issuer, must still be valid when the session is made, so a reset that
// revokes the token does not leave a session it started a moment before.
func IssueSessionFromToken(ctx context.Context, pool *db.Pool, principalID uuid.UUID, issuer uuid.UUID) (string, ClientCredential, error) {
	return issueSession(ctx, pool, principalID, SignInToken, func(ctx context.Context, tx pgx.Tx) error {
		return requireActiveIssuer(ctx, tx, principalID, &issuer)
	})
}

// IssueSessionFromPasskey is IssueSession for a passkey sign-in: the
// passkey must still exist when the session is made, so a reset that
// removes it a moment after it verified does not leave a session behind.
func IssueSessionFromPasskey(ctx context.Context, pool *db.Pool, principalID uuid.UUID, credentialID []byte) (string, ClientCredential, error) {
	return issueSession(ctx, pool, principalID, SignInPasskey, func(ctx context.Context, tx pgx.Tx) error {
		if err := lockCredentials(ctx, tx, principalID); err != nil {
			return err
		}
		var ok bool
		if err := tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM passkeys k JOIN principals p ON p.user_id = k.user_id
			                WHERE p.id = $1 AND k.credential_id = $2)`, principalID, credentialID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return ErrPasskeyFailed
		}
		return nil
	})
}

// issueSession makes the session. check, when set, runs first in the same
// transaction and refuses by returning an error.
func issueSession(ctx context.Context, pool *db.Pool, principalID uuid.UUID, method SignInMethod, check func(context.Context, pgx.Tx) error) (token string, cred ClientCredential, err error) {
	if method != SignInToken && !method.ProvesPerson() {
		return "", ClientCredential{}, fmt.Errorf("identity: issue session: unknown sign-in method %q", method)
	}
	expiresAt := time.Now().Add(SessionLifetime)
	store := NewStore()
	err = db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
		if check != nil {
			if err := check(ctx, tx); err != nil {
				return err
			}
		}
		var err error
		token, cred, err = store.IssueCredential(ctx, tx, principalID, SessionClientType, &expiresAt)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE client_credentials SET signed_in_with = $1 WHERE id = $2`,
			string(method), cred.ID); err != nil {
			return fmt.Errorf("identity: record sign-in method: %w", err)
		}
		cred.SignedInWith = method
		return nil
	})
	if err != nil {
		return "", ClientCredential{}, fmt.Errorf("identity: issue session: %w", err)
	}
	return token, cred, nil
}

// EndSession revokes one session. Signing out has to revoke rather than only
// clear the cookie: a cookie the browser forgets is still a valid credential
// to anyone who captured it, and "log out" has to mean the token stops
// working, not that this browser stopped sending it.
func EndSession(ctx context.Context, pool *db.Pool, credentialID uuid.UUID) error {
	store := NewStore()
	err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
		return store.RevokeCredentialByID(ctx, tx, credentialID)
	})
	// Already revoked or already gone is the end state being asked for.
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("identity: end session: %w", err)
	}
	return nil
}
