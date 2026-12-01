package http

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/identity"
)

type meResponse struct {
	PrincipalID         string `json:"principal_id"`
	Kind                string `json:"kind"` // "user" | "service"
	Email               string `json:"email,omitempty"`
	DisplayName         string `json:"display_name,omitempty"`
	Name                string `json:"name,omitempty"` // set for a ServicePrincipal instead of email/display_name
	IsInstallationAdmin bool   `json:"is_installation_admin"`
	// HasPassword says whether this account can sign in with a password at
	// all. The interface needs it to tell two states apart that look alike:
	// changing a password, which must ask for the current one, and setting a
	// first one, which cannot. Guessing from "signed in with a token" would
	// be wrong for anyone who has both (docs/adr/0019).
	//
	// Whether a password exists is not a secret from its own owner, and this
	// endpoint only ever describes the caller.
	HasPassword bool `json:"has_password"`
	// MustChangePassword: this session's password is a temporary one an
	// administrator set; the interface shows only the form to replace it,
	// and every other request answers 403 password_change_required
	// (docs/adr/0041).
	MustChangePassword bool `json:"must_change_password,omitempty"`
	// SignedInWith is how this browser session began: password, passkey,
	// ldap, oidc, setup or token. Absent for a token itself.
	SignedInWith string `json:"signed_in_with,omitempty"`
	// SignedInAsPerson says whether this request may do what only a person
	// in the interface may: approving, accepting, deleting. A session from a
	// token may not, and the interface says so before someone tries
	// (docs/adr/0046).
	SignedInAsPerson bool `json:"signed_in_as_person"`
}

// getMe resolves the authenticated caller's own identity — the web UI's
// login flow uses this to validate a pasted PAT and to render "signed in
// as ...". It is also how sign-in is confirmed: the session cookie is set by
// the server and unreadable in the page, so the only honest check that a
// credential works is a request that needed one (docs/adr/0019). IsInstallationAdmin is the web UI's only way
// to decide whether to show the Administration nav entry at all —
// docs/adr/0017 deliberately has no cheaper way to ask "am I an admin"
// than this.
func (d Deps) getMe(w http.ResponseWriter, r *http.Request) {
	principalID := principalIDFrom(r.Context())

	method := signedInWithFrom(r.Context())
	resp := meResponse{
		MustChangePassword: passwordChangeRequiredFrom(r.Context()),
		SignedInWith:       string(method),
		SignedInAsPerson:   method.ProvesPerson(),
	}
	var callerUserID *uuid.UUID
	err := db.WithPrincipal(r.Context(), d.Pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		identityStore := identity.NewStore()
		p, err := identityStore.GetPrincipal(r.Context(), tx, principalID)
		if err != nil {
			return err
		}
		resp.PrincipalID = p.ID.String()
		resp.Kind = string(p.Kind)

		switch p.Kind {
		case identity.PrincipalKindUser:
			u, err := identityStore.GetUser(r.Context(), tx, *p.UserID)
			if err != nil {
				return err
			}
			resp.Email = u.Email
			resp.DisplayName = u.DisplayName
			callerUserID = p.UserID
			_, err = identityStore.GetPasswordHash(r.Context(), tx, *p.UserID)
			switch {
			case err == nil:
				resp.HasPassword = true
			case errors.Is(err, identity.ErrNoLocalPassword):
				resp.HasPassword = false
			default:
				return err
			}
		case identity.PrincipalKindService:
			sp, err := identityStore.GetServicePrincipal(r.Context(), tx, *p.ServicePrincipalID)
			if err != nil {
				return err
			}
			resp.Name = sp.Name
		}
		return nil
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	// A second, separate transaction — not nested inside the one above,
	// which risks pool exhaustion/deadlock under a small connection pool
	// (same reasoning as internal/skills/internal/gates' checkScopeTarget
	// calling installation.Store directly instead of going through
	// Service inside an already-open tx).
	if callerUserID != nil {
		isAdmin, err := d.Installation.IsAdmin(r.Context(), principalID, *callerUserID)
		if err != nil {
			writeDomainError(w, r, err)
			return
		}
		resp.IsInstallationAdmin = isAdmin
	}

	writeJSON(w, http.StatusOK, resp)
}

type myProjectResponse struct {
	Namespace  string `json:"namespace"`
	Slug       string `json:"slug"`
	Name       string `json:"name"`
	Visibility string `json:"visibility"`
	Role       string `json:"role"`
}

// listMyProjects lists every project the caller is a member of — the web
// UI's dashboard project picker. No dedicated "list projects" endpoint
// existed before; every other project route requires already knowing a
// namespace/slug.
func (d Deps) listMyProjects(w http.ResponseWriter, r *http.Request) {
	principalID := principalIDFrom(r.Context())

	var list []myProjectResponse
	err := db.WithPrincipal(r.Context(), d.Pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		memberships, err := d.Projects.ListForPrincipal(r.Context(), tx, principalID)
		if err != nil {
			return err
		}
		list = make([]myProjectResponse, len(memberships))
		for i, m := range memberships {
			list[i] = myProjectResponse{
				Namespace: m.NamespaceSlug, Slug: m.Project.Slug, Name: m.Project.Name,
				Visibility: string(m.Project.Visibility), Role: string(m.Role),
			}
		}
		return nil
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type myOrganizationResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// listMyOrganizations lists every organization the caller belongs to — the
// web UI's dashboard org picker. organization_members is keyed by User, not
// Principal (docs/adr/0006), so a ServicePrincipal caller trivially has none
// — that's reported as an empty list, not an error, since "no orgs" is the
// correct answer for that caller, not a forbidden request.
func (d Deps) listMyOrganizations(w http.ResponseWriter, r *http.Request) {
	principalID := principalIDFrom(r.Context())

	var userID *uuid.UUID
	err := db.WithPrincipal(r.Context(), d.Pool, db.Principal{ID: principalID}, func(tx pgx.Tx) error {
		p, err := identity.NewStore().GetPrincipal(r.Context(), tx, principalID)
		if err != nil {
			return err
		}
		userID = p.UserID
		return nil
	})
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	if userID == nil {
		writeJSON(w, http.StatusOK, []myOrganizationResponse{})
		return
	}

	memberships, err := d.Organizations.ListMine(r.Context(), principalID, *userID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}
	out := make([]myOrganizationResponse, len(memberships))
	for i, m := range memberships {
		out[i] = myOrganizationResponse{ID: m.Organization.ID.String(), Name: m.Organization.Name, Role: string(m.Role)}
	}
	writeJSON(w, http.StatusOK, out)
}

type waitingResponse struct {
	Project   string `json:"project"`
	Role      string `json:"role"`
	ID        string `json:"id"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	ClaimedAt string `json:"claimed_at,omitempty"`
	Summary   string `json:"summary"`
}

// listWaiting answers "is anything waiting on me" in one request.
//
// Before it, the only way to ask was handoffs/current once per project,
// which the web UI did — acceptable while membership is small and the wrong
// shape regardless. The project path travels with each row because the
// answer is useless without it.
//
// The body is included, unlike the per-project handoff list. A handoff
// summary is the whole point of the question: "something is waiting in
// acme/platform" without saying what sends the reader on another round
// trip, and the row count here is bounded by how many projects have work in
// them, not by how much the system holds. A project whose body cannot be
// decrypted is still listed, with an empty summary — a key problem in one
// project must not hide the other projects' work.
func (d Deps) listWaiting(w http.ResponseWriter, r *http.Request) {
	principalID := principalIDFrom(r.Context())

	waiting, err := d.Handoffs.ListWaiting(r.Context(), principalID)
	if err != nil {
		writeDomainError(w, r, err)
		return
	}

	out := make([]waitingResponse, len(waiting))
	for i, h := range waiting {
		out[i] = waitingResponse{
			Project: h.ProjectPath, Role: h.Role, ID: h.ID.String(),
			Status: h.Status, CreatedAt: h.CreatedAt.Format(time.RFC3339),
		}
		if h.ClaimedAt != nil {
			out[i].ClaimedAt = h.ClaimedAt.Format(time.RFC3339)
		}
		if _, body, err := d.Handoffs.Get(r.Context(), principalID, h.ProjectID, h.ID); err == nil {
			out[i].Summary = body.Summary
		}
	}
	writeJSON(w, http.StatusOK, out)
}
