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
