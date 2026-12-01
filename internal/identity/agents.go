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
	"github.com/jackc/pgx/v5/pgconn"
)

// AgentClientType marks the credential of a personal agent (docs/adr/0044).
const AgentClientType = "agent"

// MaxAgentName bounds a personal agent's name, as the column does.
const MaxAgentName = 64

var (
	ErrAgentName        = errors.New("identity: an agent needs a name of 1 to 64 characters")
	ErrAgentExists      = errors.New("identity: you already have an active agent with that name")
	ErrAgentNeedsPerson = errors.New("identity: a personal agent is created by a person signed in to the interface")
)

// PersonalAgent is a named token of a person. It acts as that person,
// wherever they have access, and is shown as "person · name".
type PersonalAgent struct {
	ID         uuid.UUID
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	ExpiresAt  *time.Time
}

// CreatePersonalAgent issues a token named name for principalID. Only a
// person on a browser session may do it: a token minting another token
// would outlive the revocation of the first.
func (s *Store) CreatePersonalAgent(
	ctx context.Context, tx pgx.Tx, principalID uuid.UUID, clientID *uuid.UUID, name string, expiresAt *time.Time,
) (string, PersonalAgent, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > MaxAgentName {
		return "", PersonalAgent{}, ErrAgentName
	}
	ok, err := IsPersonSignedIn(ctx, tx, principalID, clientID)
	if err != nil {
		return "", PersonalAgent{}, err
	}
	if !ok {
		return "", PersonalAgent{}, ErrAgentNeedsPerson
	}
	if err := ValidateExpiresAt(expiresAt); err != nil {
		return "", PersonalAgent{}, err
	}
	if err := requireActiveIssuer(ctx, tx, principalID, clientID); err != nil {
		return "", PersonalAgent{}, err
	}
	// A savepoint, so a duplicate name leaves the caller's transaction
	// usable for the error it reports.
	if _, err := tx.Exec(ctx, `SAVEPOINT personal_agent`); err != nil {
		return "", PersonalAgent{}, err
	}
	token, cred, err := s.IssueCredential(ctx, tx, principalID, AgentClientType, expiresAt)
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE client_credentials SET agent_name = $1 WHERE id = $2`, name, cred.ID)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		_, _ = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT personal_agent`)
		return "", PersonalAgent{}, ErrAgentExists
	}
	if err != nil {
		return "", PersonalAgent{}, fmt.Errorf("identity: create personal agent: %w", err)
	}
	return token, PersonalAgent{ID: cred.ID, Name: name, CreatedAt: cred.CreatedAt, ExpiresAt: cred.ExpiresAt}, nil
}

// ListPersonalAgents lists principalID's active agents, newest first.
func (s *Store) ListPersonalAgents(ctx context.Context, tx pgx.Tx, principalID uuid.UUID) ([]PersonalAgent, error) {
	rows, err := tx.Query(ctx,
		`SELECT id, agent_name, created_at, last_used_at, expires_at FROM client_credentials
		 WHERE principal_id = $1 AND agent_name IS NOT NULL AND revoked_at IS NULL
		 ORDER BY created_at DESC`, principalID)
	if err != nil {
		return nil, fmt.Errorf("identity: list personal agents: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PersonalAgent, error) {
		var a PersonalAgent
		err := r.Scan(&a.ID, &a.Name, &a.CreatedAt, &a.LastUsedAt, &a.ExpiresAt)
		return a, err
	})
	if err != nil {
		return nil, fmt.Errorf("identity: list personal agents: %w", err)
	}
	return out, nil
}

// RevokePersonalAgent revokes one of principalID's agents; anything else,
// including a plain token, is not found.
func (s *Store) RevokePersonalAgent(ctx context.Context, tx pgx.Tx, principalID, agentID uuid.UUID) error {
	tag, err := tx.Exec(ctx,
		`UPDATE client_credentials SET revoked_at = now()
		 WHERE id = $1 AND principal_id = $2 AND agent_name IS NOT NULL AND revoked_at IS NULL`,
		agentID, principalID)
	if err != nil {
		return fmt.Errorf("identity: revoke personal agent: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// IsPersonSignedIn reports whether clientID is a browser session of the user
// principal principalID that the person began themselves: a password, a
// passkey, the directory, single sign-on or first-run setup. It is the one
// check behind everything only a person in the interface may do (approving
// a skill, accepting an idea, deciding about a decision, deleting an
// account or a project, creating a personal agent).
//
// A token is not a person, and neither is a session exchanged for one
// (docs/adr/0046): an agent holding a person's token can make that session
// as easily as the person can.
func IsPersonSignedIn(ctx context.Context, tx pgx.Tx, principalID uuid.UUID, clientID *uuid.UUID) (bool, error) {
	if clientID == nil {
		return false, nil
	}
	var kind, clientType string
	var method *string
	err := tx.QueryRow(ctx,
		`SELECT p.kind, c.client_type, c.signed_in_with FROM client_credentials c JOIN principals p ON p.id = c.principal_id
		 WHERE c.id = $1 AND c.principal_id = $2`, *clientID, principalID,
	).Scan(&kind, &clientType, &method)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("identity: read credential: %w", err)
	}
	if kind != string(PrincipalKindUser) || clientType != SessionClientType || method == nil {
		return false, nil
	}
	return SignInMethod(*method).ProvesPerson(), nil
}
