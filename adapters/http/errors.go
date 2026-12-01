package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5/middleware"

	"github.com/koduj-dev/context-commander/internal/artifacts"
	"github.com/koduj-dev/context-commander/internal/audit"
	"github.com/koduj-dev/context-commander/internal/contextpack"
	"github.com/koduj-dev/context-commander/internal/events"
	"github.com/koduj-dev/context-commander/internal/gates"
	"github.com/koduj-dev/context-commander/internal/handoffs"
	"github.com/koduj-dev/context-commander/internal/history"
	"github.com/koduj-dev/context-commander/internal/ideas"
	"github.com/koduj-dev/context-commander/internal/identity"
	"github.com/koduj-dev/context-commander/internal/installation"
	"github.com/koduj-dev/context-commander/internal/members"
	"github.com/koduj-dev/context-commander/internal/memories"
	"github.com/koduj-dev/context-commander/internal/messages"
	"github.com/koduj-dev/context-commander/internal/organizations"
	"github.com/koduj-dev/context-commander/internal/paging"
	"github.com/koduj-dev/context-commander/internal/plans"
	"github.com/koduj-dev/context-commander/internal/portability"
	"github.com/koduj-dev/context-commander/internal/projects"
	"github.com/koduj-dev/context-commander/internal/quota"
	"github.com/koduj-dev/context-commander/internal/retention"
	"github.com/koduj-dev/context-commander/internal/secrets"
	"github.com/koduj-dev/context-commander/internal/security"
	"github.com/koduj-dev/context-commander/internal/signin"
	"github.com/koduj-dev/context-commander/internal/skills"
)

type errorBody struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	var body errorBody
	body.Error.Code = code
	body.Error.Message = message
	_ = json.NewEncoder(w).Encode(body)
}

// maxJSONBodyBytes bounds every JSON request body this API decodes.
// Metadata bodies (names, roles, references, small text fields) never need
// more than this; the one payload-carrying exception (artifact content) has
// its own domain-level cap (artifacts.MaxSize) applied separately, before
// this would ever be hit.
const maxJSONBodyBytes = 1 << 20 // 1 MiB

// decodeJSONBody wraps r.Body in http.MaxBytesReader before decoding, so a
// body over maxJSONBodyBytes fails the read (and json.Decode) instead of a
// caller being able to make a handler buffer an unbounded body in memory —
// see docs/gotchas.md and the P2 finding this fixes: several handlers used
// to call json.NewDecoder(r.Body) with no cap at all, others used a bare
// io.LimitReader inconsistently. Every handler in this package should call
// this instead of decoding r.Body directly.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	return json.NewDecoder(r.Body).Decode(dst)
}

// writeDomainError maps a domain error to the uniform HTTP error envelope —
// the same status/code mapping regardless of which domain service the
// error came from, and the same shape adapters/mcp uses for its own error
// mapping, so a client sees one consistent error model across transports
// (docs/architecture-cookbook.md §22: "Error model including authorization
// and write conflict").
// writeDomainError maps a domain error onto the API's envelope.
//
// It takes the request so the one branch that cannot explain itself — the
// default, a 500 — can say in the log what actually happened. It used to
// discard `err` there and write "internal error", which is the right thing
// to tell a caller and leaves nothing at all for whoever has to find out
// why: a missing column cost a debugging round whose only symptom was a 500
// and an empty log.
func writeDomainError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, artifacts.ErrNotFound), errors.Is(err, artifacts.ErrDeleted), errors.Is(err, projects.ErrNotFound),
		errors.Is(err, organizations.ErrNotFound), errors.Is(err, handoffs.ErrNotFound), errors.Is(err, history.ErrNotFound),
		errors.Is(err, skills.ErrNotFound), errors.Is(err, gates.ErrNotFound), errors.Is(err, secrets.ErrNotFound),
		errors.Is(err, identity.ErrNotFound), errors.Is(err, installation.ErrNotFound),
		errors.Is(err, contextpack.ErrNotFound), errors.Is(err, plans.ErrNotFound), errors.Is(err, signin.ErrNotFound),
		errors.Is(err, memories.ErrNotFound), errors.Is(err, ideas.ErrNotFound), errors.Is(err, messages.ErrNotFound):
		// A deleted artifact reads as "not found," not a distinct state —
		// same reasoning as a non-member's Resolve: don't hand out more
		// information than "you can't have this."
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, artifacts.ErrForbidden), errors.Is(err, events.ErrForbidden), errors.Is(err, organizations.ErrForbidden),
		errors.Is(err, audit.ErrForbidden), errors.Is(err, handoffs.ErrForbidden), errors.Is(err, history.ErrForbidden),
		errors.Is(err, skills.ErrForbidden), errors.Is(err, gates.ErrForbidden), errors.Is(err, secrets.ErrForbidden),
		errors.Is(err, installation.ErrForbidden), errors.Is(err, members.ErrForbidden), errors.Is(err, portability.ErrForbidden),
		errors.Is(err, contextpack.ErrForbidden), errors.Is(err, security.ErrForbidden), errors.Is(err, plans.ErrForbidden),
		errors.Is(err, memories.ErrForbidden), errors.Is(err, messages.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, messages.ErrNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", messages.ErrNeedsPerson.Error())
	case errors.Is(err, messages.ErrInvalid), errors.Is(err, messages.ErrNoClient):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, ideas.ErrNeedsPerson):
		// Its own code: the interface explains it differently from a role
		// the caller lacks, and an agent must not read it as one to retry.
		writeError(w, http.StatusForbidden, "needs_person", ideas.ErrNeedsPerson.Error())
	case errors.Is(err, ideas.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, ideas.ErrAlreadyClaimed):
		writeError(w, http.StatusConflict, "already_claimed", "this idea is claimed by another client")
	case errors.Is(err, ideas.ErrNotClaimant):
		writeError(w, http.StatusConflict, "not_claimant", ideas.ErrNotClaimant.Error())
	case errors.Is(err, ideas.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, ideas.ErrInvalid), errors.Is(err, ideas.ErrNoClient):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, installation.ErrAlreadyAdmin):
		writeError(w, http.StatusConflict, "conflict", "user is already an installation admin")
	case errors.Is(err, identity.ErrAlreadyExists):
		// Deliberately not err.Error(): that string is a chain of package
		// prefixes written for a log, and it reaches a person through the
		// interface. Handlers that can say which field clashed answer before
		// reaching here (createInstallationUser); this is the fallback.
		writeError(w, http.StatusConflict, "conflict", "that already exists")
	case errors.Is(err, members.ErrAlreadyMember), errors.Is(err, organizations.ErrAlreadyMember):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, identity.ErrDeleteForbidden):
		writeError(w, http.StatusForbidden, "forbidden", identity.ErrDeleteForbidden.Error())
	case errors.Is(err, identity.ErrReservedClientType):
		writeError(w, http.StatusBadRequest, "invalid_request", identity.ErrReservedClientType.Error())
	case errors.Is(err, identity.ErrClientType):
		writeError(w, http.StatusBadRequest, "invalid_request", identity.ErrClientType.Error())
	case errors.Is(err, identity.ErrAgentName):
		writeError(w, http.StatusBadRequest, "invalid_request", identity.ErrAgentName.Error())
	case errors.Is(err, identity.ErrAgentExists):
		writeError(w, http.StatusConflict, "conflict", identity.ErrAgentExists.Error())
	case errors.Is(err, identity.ErrIssuerRevoked):
		writeError(w, http.StatusUnauthorized, "unauthorized", "the credential making this request has been revoked")
	case errors.Is(err, identity.ErrAgentNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", identity.ErrAgentNeedsPerson.Error())
	case errors.Is(err, identity.ErrDeleteNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", "only a person signed in to the interface can delete an account")
	case errors.Is(err, identity.ErrDeleteConfirmation):
		writeError(w, http.StatusBadRequest, "confirmation_required", "confirm by sending the account's email address as \"confirm\"")
	case errors.Is(err, identity.ErrAccountGone):
		writeError(w, http.StatusNotFound, "not_found", "no such account, or it is already deleted")
	case errors.Is(err, identity.ErrLastOwner):
		writeError(w, http.StatusConflict, "last_owner", strings.TrimPrefix(err.Error(), identity.ErrLastOwner.Error()+": "))
	case errors.Is(err, identity.ErrLastAdmin):
		writeError(w, http.StatusConflict, "last_admin", strings.TrimPrefix(err.Error(), identity.ErrLastAdmin.Error()+": "))
	case errors.Is(err, retention.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden", "only an OWNER can delete a project, or cancel its deletion")
	case errors.Is(err, retention.ErrNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", "only a person signed in to the interface can delete a project")
	case errors.Is(err, retention.ErrConfirmation):
		writeError(w, http.StatusBadRequest, "confirmation_required", "confirm by sending the project's path as \"confirm\"")
	case errors.Is(err, retention.ErrLegalHold):
		writeError(w, http.StatusConflict, "legal_hold", "the project is under legal hold and cannot be deleted")
	case errors.Is(err, retention.ErrState):
		writeError(w, http.StatusConflict, "conflict", strings.TrimPrefix(err.Error(), retention.ErrState.Error()+": "))
	case errors.Is(err, members.ErrLastOwner):
		writeError(w, http.StatusConflict, "last_owner", "the project needs at least one OWNER; make someone else OWNER first")
	case errors.Is(err, members.ErrNotMember):
		writeError(w, http.StatusNotFound, "not_found", "not a member of this project")
	case errors.Is(err, members.ErrInvitationNotFound):
		writeError(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, members.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "invalid_request", members.ErrInvalidEmail.Error())
	case errors.Is(err, signin.ErrDuplicate):
		writeError(w, http.StatusConflict, "conflict", "a rule for this domain or address already exists")
	case errors.Is(err, signin.ErrInvalidValue):
		writeError(w, http.StatusBadRequest, "invalid_request", signin.ErrInvalidValue.Error())
	case errors.Is(err, signin.ErrTooManyOrganizations):
		writeError(w, http.StatusBadRequest, "invalid_request", signin.ErrTooManyOrganizations.Error())
	case errors.Is(err, signin.ErrUnknownOrganization):
		writeError(w, http.StatusBadRequest, "invalid_request", signin.ErrUnknownOrganization.Error())
	case errors.Is(err, plans.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "version conflict: the plan was changed since your expected_version")
	case errors.Is(err, memories.ErrNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", memories.ErrNeedsPerson.Error())
	case errors.Is(err, installation.ErrNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", installation.ErrNeedsPerson.Error())
	case errors.Is(err, memories.ErrAlreadyLinked), errors.Is(err, memories.ErrNotProposed):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, memories.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "version conflict: the memory was changed since your expected_version")
	case errors.Is(err, plans.ErrInvalid), errors.Is(err, plans.ErrNoClient), errors.Is(err, memories.ErrInvalid):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	case errors.Is(err, plans.ErrTooManyStreams):
		// The client falls back to polling, which is the right answer to
		// "you already have enough streams open".
		writeError(w, http.StatusTooManyRequests, "rate_limited", "this credential already holds the most open streams it may")
	case errors.Is(err, plans.ErrShuttingDown):
		w.Header().Set("Retry-After", "5")
		writeError(w, http.StatusServiceUnavailable, "unavailable", "the server is shutting down")
	case errors.Is(err, artifacts.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", "version conflict: the artifact was modified since your expected_version")
	case errors.Is(err, artifacts.ErrInvalidContent):
		writeError(w, http.StatusUnprocessableEntity, "invalid_content", err.Error())
	case errors.Is(err, artifacts.ErrBlockedByGate):
		writeError(w, http.StatusUnprocessableEntity, "blocked_by_gate", err.Error())
	case errors.Is(err, artifacts.ErrTooLarge), errors.Is(err, history.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, quota.ErrExceeded):
		// 507, not 413: the request itself is fine, and the same write would
		// succeed in a namespace with room (docs/adr/0021).
		writeError(w, http.StatusInsufficientStorage, "storage_quota_exceeded", quota.ErrExceeded.Error())
	case errors.Is(err, handoffs.ErrAlreadyClaimed):
		writeError(w, http.StatusConflict, "already_claimed", "this handoff was already claimed by another client")
	case errors.Is(err, handoffs.ErrInvalidTransition):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, skills.ErrChecksumMismatch):
		// Not a 404 and not a plain 500: the row exists and the request was
		// valid, but the stored bytes no longer match what was published.
		// The caller must be able to tell "this skill is gone" from "this
		// skill's content cannot be trusted" — the second is a
		// supply-chain event (docs/adr/0012), not a missing resource.
		writeError(w, http.StatusConflict, "checksum_mismatch",
			"the stored skill content no longer matches its published checksum")
	case errors.Is(err, skills.ErrBadSignature):
		writeError(w, http.StatusBadRequest, "bad_signature", skills.ErrBadSignature.Error())
	case errors.Is(err, skills.ErrBadSigner):
		writeError(w, http.StatusBadRequest, "invalid_request", skills.ErrBadSigner.Error())
	case errors.Is(err, skills.ErrSignerExists), errors.Is(err, skills.ErrAlreadyTrusted):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, skills.ErrNeedsPerson):
		writeError(w, http.StatusForbidden, "needs_person", skills.ErrNeedsPerson.Error())
	case errors.Is(err, skills.ErrSelfApproval):
		writeError(w, http.StatusForbidden, "self_approval", skills.ErrSelfApproval.Error())
	case errors.Is(err, skills.ErrUntrusted):
		writeError(w, http.StatusConflict, "untrusted_skill", skills.ErrUntrusted.Error())
	case errors.Is(err, skills.ErrTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, skills.ErrNotPromotable):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, skills.ErrNotOverridable):
		writeError(w, http.StatusConflict, "conflict", "shadowed binding is not overridable")
	case errors.Is(err, skills.ErrScopeRefRequired), errors.Is(err, gates.ErrScopeRefRequired):
		writeError(w, http.StatusBadRequest, "invalid_request", "organization/project scope requires scope_ref")
	case errors.Is(err, skills.ErrSkillVersionMismatch):
		writeError(w, http.StatusBadRequest, "invalid_request", "skill_version_id does not belong to skill_id")
	case errors.Is(err, gates.ErrUnknownGate):
		writeError(w, http.StatusBadRequest, "invalid_request", "gate_name is not a registered provider")
	case errors.Is(err, history.ErrInvalidReference):
		writeError(w, http.StatusBadRequest, "invalid_request", "referenced conversation/session/derived_from object does not belong to this project/conversation")
	case errors.Is(err, projects.ErrInvalidResolvePath), errors.Is(err, secrets.ErrInvalidName), errors.Is(err, identity.ErrInvalidExpiry),
		errors.Is(err, members.ErrInvalidRole), errors.Is(err, organizations.ErrInvalidRole),
		errors.Is(err, members.ErrUnknownPrincipal), errors.Is(err, organizations.ErrUnknownUser),
		errors.Is(err, paging.ErrInvalidCursor), errors.Is(err, installation.ErrInvalidLimit):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		// The caller still gets no detail — an internal error's text is a
		// chain of package prefixes written for an operator, and some of it
		// would describe rows the caller may not see. The operator gets all
		// of it.
		slog.ErrorContext(r.Context(), "unhandled error in HTTP handler",
			"err", err,
			"method", r.Method,
			"path", r.URL.Path,
			"request_id", middleware.GetReqID(r.Context()),
		)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// internalError writes the API's opaque 500 and logs what caused it.
//
// Distinct from writeDomainError's default branch: that one is for an error
// nothing classified, and says so. This is for the cases a handler already
// understands — it knows which operation failed and names it, which is the
// difference between "unhandled error" and "could not store the password" in
// a log someone is reading at the wrong hour.
//
// The caller still learns nothing beyond the message, which is written for a
// person and carries no row-level detail.
func internalError(w http.ResponseWriter, r *http.Request, err error, message string) {
	slog.ErrorContext(r.Context(), message,
		"err", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", middleware.GetReqID(r.Context()),
	)
	writeError(w, http.StatusInternalServerError, "internal", message)
}
