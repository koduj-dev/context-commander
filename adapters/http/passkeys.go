package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/koduj-dev/context-commander/internal/identity"
	"github.com/koduj-dev/context-commander/internal/security"
)

// Passkeys (docs/adr/0047). Signing in is two requests: begin hands the
// browser a challenge, finish takes the device's signed answer and starts a
// session that proves the person (docs/adr/0046). Registering one is the
// same pair, under /me, and needs the person signed in already.

type passkeyCeremonyResponse struct {
	Ceremony string `json:"ceremony"`
	// Options is what the browser passes to navigator.credentials, with
	// binary fields base64url-encoded.
	Options any `json:"options"`
}

type passkeyFinishRequest struct {
	Ceremony   string          `json:"ceremony"`
	Name       string          `json:"name,omitempty"`
	Credential json.RawMessage `json:"credential"`
}

type passkeyResponse struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	Synced     bool    `json:"synced"`
}

func passkeyResponseFrom(k identity.Passkey) passkeyResponse {
	return passkeyResponse{
		ID: k.ID.String(), Name: k.Name, CreatedAt: k.CreatedAt.UTC().Format(time.RFC3339),
		LastUsedAt: formatTimePtr(k.LastUsedAt), Synced: k.Synced,
	}
}

// passkeysConfigured answers 404 when this installation has no public URL
// to bind passkeys to, which is the same as the feature not existing here.
func (d Deps) passkeysConfigured(w http.ResponseWriter) bool {
	if d.Passkeys == nil {
		writeError(w, http.StatusNotFound, "not_found", "passkeys are not configured on this installation")
		return false
	}
	return true
}

func (d Deps) beginPasskeySignIn(w http.ResponseWriter, r *http.Request) {
	if !requireBrowserRequest(w, r) || !d.passkeysConfigured(w) {
		return
	}
	id, assertion, err := d.Passkeys.BeginLogin(r.Context())
	if errors.Is(err, identity.ErrPasskeyBusy) {
		writePasskeyError(w, r, err)
		return
	}
	if err != nil {
		internalError(w, r, err, "could not start a passkey sign-in")
		return
	}
	writeJSON(w, http.StatusOK, passkeyCeremonyResponse{Ceremony: id.String(), Options: assertion})
}

func (d Deps) finishPasskeySignIn(w http.ResponseWriter, r *http.Request) {
	if !requireBrowserRequest(w, r) || !d.passkeysConfigured(w) {
		return
	}
	var req passkeyFinishRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		return
	}
	ceremony, err := uuid.Parse(req.Ceremony)
	if err != nil || len(req.Credential) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "ceremony and credential are required")
		return
	}
	principal, credentialID, detail, err := d.Passkeys.FinishLogin(r.Context(), ceremony, req.Credential)
	if errors.Is(err, identity.ErrPasskeyFailed) {
		slog.InfoContext(r.Context(), "passkey sign-in failed", "detail", detail,
			"request_id", middleware.GetReqID(r.Context()))
		d.recordSignInFailure(r, "passkey sign-in did not verify", security.KindAuthenticationFailed)
		writeError(w, http.StatusUnauthorized, "passkey_failed", "that passkey could not be verified")
		return
	}
	if err != nil {
		internalError(w, r, err, "could not complete the passkey sign-in")
		return
	}
	d.issueSessionResponse(w, r, principal.ID, identity.SignInPasskey, &sessionSource{passkey: credentialID})
}

func writePasskeyError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, identity.ErrPasskeyNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", identity.ErrPasskeyNeedsPerson.Error())
	case errors.Is(err, identity.ErrPasskeyName):
		writeError(w, http.StatusBadRequest, "invalid_request", identity.ErrPasskeyName.Error())
	case errors.Is(err, identity.ErrPasskeyExists):
		writeError(w, http.StatusConflict, "conflict", identity.ErrPasskeyExists.Error())
	case errors.Is(err, identity.ErrPasskeyRegistration):
		writeError(w, http.StatusBadRequest, "passkey_failed", identity.ErrPasskeyRegistration.Error())
	case errors.Is(err, identity.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such passkey")
	case errors.Is(err, identity.ErrPasskeyBusy):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "overloaded", identity.ErrPasskeyBusy.Error())
	case errors.Is(err, identity.ErrIssuerRevoked):
		writeError(w, http.StatusUnauthorized, "unauthorized", identity.ErrIssuerRevoked.Error())
	default:
		internalError(w, r, err, "could not complete the passkey request")
	}
}

func (d Deps) listOwnPasskeys(w http.ResponseWriter, r *http.Request) {
	if !d.passkeysConfigured(w) {
		return
	}
	keys, err := identity.ListPasskeys(r.Context(), d.Pool, principalIDFrom(r.Context()))
	if err != nil {
		internalError(w, r, err, "could not list passkeys")
		return
	}
	out := make([]passkeyResponse, 0, len(keys))
	for _, k := range keys {
		out = append(out, passkeyResponseFrom(k))
	}
	writeJSON(w, http.StatusOK, out)
}

func (d Deps) beginPasskeyRegistration(w http.ResponseWriter, r *http.Request) {
	if !d.passkeysConfigured(w) {
		return
	}
	id, creation, err := d.Passkeys.BeginRegistration(r.Context(), principalIDFrom(r.Context()), clientIDFrom(r.Context()))
	if err != nil {
		writePasskeyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, passkeyCeremonyResponse{Ceremony: id.String(), Options: creation})
}

func (d Deps) finishPasskeyRegistration(w http.ResponseWriter, r *http.Request) {
	if !d.passkeysConfigured(w) {
		return
	}
	var req passkeyFinishRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		return
	}
	ceremony, err := uuid.Parse(req.Ceremony)
	if err != nil || len(req.Credential) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_request", "ceremony and credential are required")
		return
	}
	k, err := d.Passkeys.FinishRegistration(r.Context(), principalIDFrom(r.Context()), clientIDFrom(r.Context()),
		ceremony, req.Name, req.Credential)
	if err != nil {
		writePasskeyError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, passkeyResponseFrom(k))
}

func (d Deps) deleteOwnPasskey(w http.ResponseWriter, r *http.Request) {
	if !d.passkeysConfigured(w) {
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "passkey id must be a UUID")
		return
	}
	if err := identity.DeletePasskey(r.Context(), d.Pool, principalIDFrom(r.Context()), clientIDFrom(r.Context()), id); err != nil {
		writePasskeyError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
