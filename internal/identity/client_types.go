package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// MaxClientType bounds the label a token is issued under.
const MaxClientType = 64

// ErrReservedClientType is a token requested under a client type the server
// gives only to credentials it makes itself: "session" (a person signed in
// to the interface) and "agent" (a personal agent, docs/adr/0044). Every
// "only a person may do this" check trusts the session type, so a token that
// could be issued as one would let any token holder act as the person.
var ErrReservedClientType = errors.New(`identity: client_type "session" and "agent" are reserved; name the client something else`)

// ErrClientType is an empty or overlong client type.
var ErrClientType = errors.New("identity: client_type needs 1 to 64 characters")

// reservedClientTypes are the client types the server assigns itself.
var reservedClientTypes = []string{SessionClientType, AgentClientType}

// ValidateClientType checks a client type someone asked a token to be
// issued under, and returns it trimmed.
func ValidateClientType(ct string) (string, error) {
	ct = strings.TrimSpace(ct)
	if ct == "" || utf8.RuneCountInString(ct) > MaxClientType {
		return "", ErrClientType
	}
	for _, r := range reservedClientTypes {
		if strings.EqualFold(ct, r) {
			return "", ErrReservedClientType
		}
	}
	return ct, nil
}

// IssueToken issues a personal access token under a client type the caller
// chose. Sessions and personal agents have their own constructors; this one
// refuses their types.
func (s *Store) IssueToken(ctx context.Context, tx pgx.Tx, principalID uuid.UUID, clientType string, expiresAt *time.Time) (string, ClientCredential, error) {
	ct, err := ValidateClientType(clientType)
	if err != nil {
		return "", ClientCredential{}, err
	}
	return s.IssueCredential(ctx, tx, principalID, ct, expiresAt)
}

// ErrIssuerRevoked is a request to issue a credential whose own credential
// was revoked while it ran, by a reset that revoked everything.
var ErrIssuerRevoked = errors.New("identity: the credential making this request has been revoked")

// lockCredentials serialises issuing and revoking a principal's
// credentials. Without it a request authenticated a moment before a
// revoke-everything reset could insert its new token just after the reset
// committed, and that token would survive it. The lock is a transaction
// advisory lock keyed on the principal, released at commit.
func lockCredentials(ctx context.Context, tx pgx.Tx, principalID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('credentials:' || $1::text, 0))`, principalID); err != nil {
		return fmt.Errorf("identity: lock credentials: %w", err)
	}
	return nil
}

// requireActiveIssuer takes the principal's credential lock and then checks
// that issuer, the credential making the request, is still valid. Under the
// lock, a revocation is either already committed, and seen here, or waits
// until this transaction's new credential exists, and revokes it too.
func requireActiveIssuer(ctx context.Context, tx pgx.Tx, principalID uuid.UUID, issuer *uuid.UUID) error {
	if err := lockCredentials(ctx, tx, principalID); err != nil {
		return err
	}
	if issuer == nil {
		return ErrIssuerRevoked
	}
	var active bool
	err := tx.QueryRow(ctx,
		`SELECT revoked_at IS NULL AND (expires_at IS NULL OR expires_at > now())
		 FROM client_credentials WHERE id = $1 AND principal_id = $2`, *issuer, principalID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !active) {
		return ErrIssuerRevoked
	}
	if err != nil {
		return fmt.Errorf("identity: check issuing credential: %w", err)
	}
	return nil
}

// IssueTokenAs is IssueToken for a principal issuing its own token with
// the credential issuer, which must still be valid when the token is made.
func (s *Store) IssueTokenAs(ctx context.Context, tx pgx.Tx, issuer *uuid.UUID, principalID uuid.UUID, clientType string, expiresAt *time.Time) (string, ClientCredential, error) {
	if err := requireActiveIssuer(ctx, tx, principalID, issuer); err != nil {
		return "", ClientCredential{}, err
	}
	return s.IssueToken(ctx, tx, principalID, clientType, expiresAt)
}

// ErrNotPersonToken is a token that cannot be exchanged for a browser
// session: a personal agent's, a service principal's, or a session's own.
var ErrNotPersonToken = errors.New("identity: only a person's own access token can be exchanged for a session; agent and service tokens cannot")

// CheckSessionExchange refuses to turn a credential into a browser session
// unless it is a user's plain access token. A session is what every
// "only a person" check trusts; an agent holding its own token must not be
// able to get one.
func CheckSessionExchange(ctx context.Context, tx pgx.Tx, cred ClientCredential) error {
	var kind, clientType string
	var agent *string
	err := tx.QueryRow(ctx,
		`SELECT p.kind, c.client_type, c.agent_name FROM client_credentials c JOIN principals p ON p.id = c.principal_id WHERE c.id = $1`,
		cred.ID).Scan(&kind, &clientType, &agent)
	if err != nil {
		return fmt.Errorf("identity: check session exchange: %w", err)
	}
	if kind != string(PrincipalKindUser) || agent != nil {
		return ErrNotPersonToken
	}
	for _, r := range reservedClientTypes {
		if strings.EqualFold(clientType, r) {
			return ErrNotPersonToken
		}
	}
	return nil
}
