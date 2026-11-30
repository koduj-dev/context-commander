package http

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/identity"
)

// Personal agents (docs/adr/0044): named tokens of the caller, which act as
// the caller wherever they have access. Self-only, like /me/tokens.

type personalAgentResponse struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at,omitempty"`
	ExpiresAt  *string `json:"expires_at,omitempty"`
	// Token is present only in the answer to the create that issued it.
	Token string `json:"token,omitempty"`
}

func toPersonalAgentResponse(a identity.PersonalAgent) personalAgentResponse {
	out := personalAgentResponse{ID: a.ID.String(), Name: a.Name, CreatedAt: a.CreatedAt.Format(time.RFC3339)}
	if a.LastUsedAt != nil {
		s := a.LastUsedAt.Format(time.RFC3339)
		out.LastUsedAt = &s
	}
	if a.ExpiresAt != nil {
		s := a.ExpiresAt.Format(time.RFC3339)
		out.ExpiresAt = &s
	}
	return out
}

// createPersonalAgent is POST /me/agents {name, expires_in_seconds?}. A
// browser session only: an agent cannot mint another agent.
func (d Deps) createPersonalAgent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name             string `json:"name"`
		ExpiresInSeconds *int64 `json:"expires_in_seconds"`
	}
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "malformed JSON body")
		return
	}
	var expiresAt *time.Time
	if req.ExpiresInSeconds != nil {
		t := time.Now().Add(time.Duration(*req.ExpiresInSeconds) * time.Second)
		expiresAt = &t
	}
	principalID := principalIDFrom(r.Context())
	var token string
	var agent identity.PersonalAgent
	err := db.WithPrincipal(r.Context(), d.Pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		var err error
		token, agent, err = identity.NewStore().CreatePersonalAgent(r.Context(), tx, principalID, clientIDFrom(r.Context()), req.Name, expiresAt)
		return err
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	out := toPersonalAgentResponse(agent)
	out.Token = token
	writeJSON(w, http.StatusCreated, out)
}

// listPersonalAgents is GET /me/agents: the caller's active agents.
func (d Deps) listPersonalAgents(w http.ResponseWriter, r *http.Request) {
	principalID := principalIDFrom(r.Context())
	var list []identity.PersonalAgent
	err := db.WithPrincipal(r.Context(), d.Pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		var err error
		list, err = identity.NewStore().ListPersonalAgents(r.Context(), tx, principalID)
		return err
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	out := make([]personalAgentResponse, len(list))
	for i, a := range list {
		out[i] = toPersonalAgentResponse(a)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

// revokePersonalAgent is DELETE /me/agents/{id}.
func (d Deps) revokePersonalAgent(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "id must be a UUID")
		return
	}
	principalID := principalIDFrom(r.Context())
	err = db.WithPrincipal(r.Context(), d.Pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		return identity.NewStore().RevokePersonalAgent(r.Context(), tx, principalID, id)
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
