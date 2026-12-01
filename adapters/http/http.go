// Package http maps the internal domain onto a REST API. It contains no
// business logic of its own — every handler resolves a principal (via
// internal/identity.Authenticate) and a project, then calls straight into
// the same domain services adapters/cli and adapters/mcp use.
//
// Artifact logical paths contain "/", so they travel as a query parameter
// (?path=...), never as a chi URL segment — the same lesson (object refs
// with "/" or ":" break path-segment routing) applies here as it did for
// docker-commander's image/container refs.
package http

import (
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/koduj-dev/context-commander/internal/artifacts"
	"github.com/koduj-dev/context-commander/internal/audit"
	"github.com/koduj-dev/context-commander/internal/auth"
	"github.com/koduj-dev/context-commander/internal/changes"
	"github.com/koduj-dev/context-commander/internal/clientip"
	"github.com/koduj-dev/context-commander/internal/contextpack"
	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/directory"
	"github.com/koduj-dev/context-commander/internal/events"
	"github.com/koduj-dev/context-commander/internal/firstrun"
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
	"github.com/koduj-dev/context-commander/internal/plans"
	"github.com/koduj-dev/context-commander/internal/portability"
	"github.com/koduj-dev/context-commander/internal/projects"
	"github.com/koduj-dev/context-commander/internal/ratelimit"
	"github.com/koduj-dev/context-commander/internal/retention"
	"github.com/koduj-dev/context-commander/internal/secrets"
	"github.com/koduj-dev/context-commander/internal/security"
	"github.com/koduj-dev/context-commander/internal/skills"
	"github.com/koduj-dev/context-commander/internal/telemetry"
	"github.com/koduj-dev/context-commander/internal/updatecheck"
)

// Deps bundles what every handler needs — constructed once in cmd/ccd and
// passed to NewHandler.
type Deps struct {
	Pool          *db.Pool
	Projects      *projects.Store
	Members       *members.Service
	Authz         *auth.AuthzService
	Artifacts     *artifacts.Service
	Events        *events.Service
	Organizations *organizations.Service
	Audit         *audit.Service
	Handoffs      *handoffs.Service
	History       *history.Service
	Skills        *skills.Service
	Gates         *gates.AdminService
	Secrets       *secrets.Service
	Installation  *installation.Service
	ContextPack   *contextpack.Service
	Plans         *plans.Service
	Memories      *memories.Service
	// Embeddings reports semantic search's health to administrators
	// (docs/adr/0028). Nil when no embedding provider is configured; an
	// interface, and set only when there is one, for the reason Directory
	// is (adapters/cli/serve.go ldapFromFlags).
	Embeddings  EmbeddingsStatus
	Ideas       *ideas.Service
	Messages    *messages.Service
	Changes     *changes.Service
	Portability *portability.Service
	Retention   *retention.Service
	// Telemetry counts requests by route when metrics are on; nil otherwise.
	Telemetry *telemetry.Server
	// Updates reports the running version and, if enabled, the newest
	// release (docs/adr/0043).
	Updates *updatecheck.Checker
	// Security records refusals and Limiter bounds them. Both are safe to
	// leave nil — a nil *security.Recorder records nothing and a nil
	// *ratelimit.Limiter allows everything, which is what the CLI and the
	// tests that don't exercise either one get.
	Security *security.Recorder
	Limiter  *ratelimit.Limiter
	// ClientIP says which address a request came from; nil trusts no proxy
	// (docs/adr/0029).
	ClientIP       *clientip.Resolver
	SecurityEvents *security.Service
	// Directory authenticates against LDAP when one is configured, and is nil
	// otherwise — which is what closes the path rather than opening it. It is
	// only ever asked AFTER a local password has been tried and failed
	// (docs/adr/0019).
	Directory directory.Authenticator

	// OIDC lists the OpenID Connect providers the sign-in screen offers, by
	// name. Empty closes /v1/auth/oidc entirely (docs/adr/0019).
	OIDC []directory.RedirectAuthenticator

	// OIDCCookieKey signs the cookies that carry an OIDC sign-in attempt
	// from /start to the callback. Derived from the root key for that one
	// purpose (crypto.PurposeOIDCAttemptCookie). Required when OIDC is
	// configured: without it /start refuses rather than issuing a cookie
	// nothing can verify.
	OIDCCookieKey []byte

	// Passkeys signs people in with passkeys (docs/adr/0047). Nil when the
	// installation has no public URL to bind them to, which closes every
	// passkey endpoint.
	Passkeys *identity.Passkeys

	// FirstRun holds the one-time setup code that lets the very first
	// administrator be created through the browser (docs/adr/0019). Nil once
	// the installation has users, and a nil *firstrun.Code accepts nothing —
	// so leaving it unset closes the setup endpoint rather than opening it.
	FirstRun *firstrun.Code

	// SessionCookieSecure marks the session cookie Secure. False only where
	// the operator chose cleartext (`serve --insecure-allow-cleartext`),
	// because a Secure cookie on plain HTTP is silently dropped and sign-in
	// then appears to succeed and does not work.
	SessionCookieSecure bool

	// WebFS is the embedded web UI build (web.DistFS()), served as the
	// SPA fallback for any request under "/" that isn't "/v1/*" or
	// "/healthz". Left nil in dev mode (`serve --dev`), where the UI is
	// served separately by the Vite dev server instead — see
	// adapters/cli/serve.go.
	WebFS fs.FS
}

func NewHandler(deps Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	// No middleware.RealIP: it trusts X-Forwarded-For/X-Real-IP unconditionally,
	// which is spoofable unless a reverse proxy is known to set it and strip
	// client-supplied copies first (GHSA-3fxj-6jh8-hvhx). internal/clientip
	// reads the header only from a proxy named in --trusted-proxies.
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)
	if deps.Telemetry != nil {
		r.Use(countRequests(deps.Telemetry))
	}

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	r.Route("/v1", func(r chi.Router) {
		// Public, unauthenticated endpoints. In their own Group so that
		// "which endpoints need no credential" is answerable by reading the
		// router, rather than by trusting a path list inside the
		// authentication middleware — where one typo is an auth bypass and
		// nothing fails until someone finds it.
		r.Group(func(r chi.Router) {
			r.Use(deps.limitUnauthenticated)
			// What sign-in methods this installation actually offers, so the
			// UI renders those and not a promise (docs/adr/0019).
			r.Get("/auth/methods", deps.listAuthMethods)
			r.Post("/auth/password", deps.signInWithPassword)
			// A PAT is exchanged for a session rather than kept by the page,
			// which is what lets the browser stop storing a credential.
			r.Post("/auth/token", deps.signInWithToken)
			// Passkeys: a challenge, then the device's signed answer.
			r.Post("/auth/passkey/begin", deps.beginPasskeySignIn)
			r.Post("/auth/passkey/finish", deps.finishPasskeySignIn)
			// Sign-out is public on purpose: an expired session must still be
			// able to clear its cookie, and requiring a valid credential to
			// end an invalid one leaves the browser holding it.
			r.Delete("/auth/session", deps.signOut)
			// OpenID Connect. Browser navigations, not fetches, so neither
			// carries the CSRF header: the state parameter, bound to the
			// browser by the cc_oidc_* attempt cookie, is what stands in for it.
			r.Get("/auth/oidc/{provider}/start", deps.startOIDCSignIn)
			r.Get("/auth/oidc/callback", deps.finishOIDCSignIn)

			// First run. Both refuse once the installation has a user, so
			// they stop existing in practice the moment setup completes.
			r.Get("/setup/status", deps.getSetupStatus)
			r.Post("/setup", deps.completeSetup)
		})

		r.Group(func(r chi.Router) {
			r.Use(deps.authenticateMiddleware)

			// An unmatched path under /v1 must still get the API's uniform JSON
			// error envelope, not the SPA fallback below — chi sub-routers
			// otherwise inherit the parent's NotFoundHandler.
			r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
				writeError(w, http.StatusNotFound, "not_found", "not found")
			})

			r.Get("/me", deps.getMe)
			r.Delete("/me", deps.deleteOwnAccount)
			r.Get("/me/projects", deps.listMyProjects)
			// Every project's state of work in numbers, for the home screen.
			r.Get("/me/projects/overview", deps.myProjectsOverview)
			r.Get("/me/projects/pending-deletion", deps.myPendingDeletions)
			r.Post("/me/projects/pending-deletion/{projectID}/cancel", deps.cancelDeletion)
			r.Get("/me/handoffs", deps.listWaiting)
			r.Get("/me/organizations", deps.listMyOrganizations)
			r.Post("/me/tokens", deps.issueToken)
			r.Get("/me/tokens", deps.listTokens)
			// Personal agents: named tokens that act as the caller (docs/adr/0044).
			r.Get("/me/agents", deps.listPersonalAgents)
			r.Post("/me/agents", deps.createPersonalAgent)
			r.Delete("/me/agents/{id}", deps.revokePersonalAgent)
			r.Put("/me/password", deps.changeOwnPassword)
			r.Get("/me/passkeys", deps.listOwnPasskeys)
			r.Post("/me/passkeys/begin", deps.beginPasskeyRegistration)
			r.Post("/me/passkeys", deps.finishPasskeyRegistration)
			r.Delete("/me/passkeys/{id}", deps.deleteOwnPasskey)
			r.Get("/me/sessions", deps.listOwnSessions)
			r.Get("/me/storage", deps.getMyStorage)
			// Where everyone is, across every project the caller is in.
			r.Get("/me/presence", deps.getMyPresence)
			// Plan search across every project the caller can read plans in.
			r.Get("/me/plans/search", deps.searchMyPlans)
			r.Get("/me/ideas/counts", deps.myIdeaCounts)
			// The calling session's inbox of messages from people (docs/adr/0032).
			r.Get("/me/inbox", deps.getMyInbox)
			r.Post("/me/inbox/ack", deps.ackMyInbox)
			// Memory search across every project the caller can read (docs/adr/0025).
			r.Get("/me/memories/search", deps.searchMyMemories)
			// The same, pushed: "something changed", never what (docs/adr/0022).
			r.Get("/me/presence/events", deps.streamMyPresence)
			// What a turn cost, from a client hook (deploy/mcp-clients).
			r.Post("/me/usage", deps.reportUsage)
			r.Get("/me/usage/summary", deps.myUsage)
			r.Delete("/me/sessions/{id}", deps.revokeOwnSession)
			r.Delete("/me/tokens/{id}", deps.revokeToken)

			r.Post("/projects", deps.createProject)

			// The skill registry is a top-level resource, not a project one:
			// packages live at a scope of their own (docs/adr/0018) and an
			// installation-wide one belongs to no project. Only the *bindings*
			// below — which project uses which skill — are project-scoped.
			r.Route("/skills", func(r chi.Router) {
				r.Post("/", deps.publishSkill)
				r.Get("/", deps.searchSkills)
				r.Post("/promote", deps.promoteSkill)
				// Registered before "/{skillID}/...": chi prefers static
				// segments, so "versions" is not read as a skill id.
				r.Get("/versions/{skillVersionID}", deps.getSkillVersion)
				r.Post("/versions/{skillVersionID}/approve", deps.approveSkillVersion)
				r.Get("/{skillID}", deps.getSkill)
				r.Get("/{skillID}/versions", deps.listSkillVersions)
			})

			r.Post("/organizations", deps.createOrganization)
			r.Post("/organizations/{id}/members", deps.addOrganizationMember)
			r.Get("/organizations/{id}/members", deps.listOrganizationMembers)
			r.Get("/organizations/{id}/audit", deps.queryOrganizationAudit)
			r.Get("/organizations/{id}/skill-signers", deps.listSkillSigners)
			r.Post("/organizations/{id}/skill-signers", deps.addSkillSigner)
			r.Delete("/organizations/{id}/skill-signers/{signerID}", deps.revokeSkillSigner)

			r.Route("/installation", func(r chi.Router) {
				r.Get("/admins", deps.listInstallationAdmins)
				r.Get("/version", deps.getVersion)
				r.Get("/skill-signers", deps.listSkillSigners)
				r.Post("/skill-signers", deps.addSkillSigner)
				r.Delete("/skill-signers/{signerID}", deps.revokeSkillSigner)
				r.Get("/stats", deps.getInstallationStats)
				r.Get("/embeddings", deps.getEmbeddingsStatus)
				r.Get("/trends", deps.getInstallationTrends)
				r.Get("/storage", deps.listInstallationStorage)
				r.Put("/storage/{id}", deps.setNamespaceStorageLimit)
				r.Get("/users", deps.listInstallationUsers)
				r.Post("/users", deps.createInstallationUser)
				r.Put("/users/{id}/password", deps.setUserPassword)
				r.Delete("/users/{id}", deps.deleteInstallationUser)
				r.Get("/service-principals", deps.listServicePrincipals)
				r.Post("/service-principals", deps.createServicePrincipal)
				r.Post("/principals/{id}/tokens", deps.issueCredentialFor)
				r.Get("/principals/{id}/tokens", deps.listCredentialsFor)
				r.Delete("/tokens/{id}", deps.revokeCredentialFor)
				r.Get("/security-events", deps.listSecurityEvents)
				r.Get("/signin-rules", deps.listSignInRules)
				r.Post("/signin-rules", deps.createSignInRule)
				r.Put("/signin-rules/{id}/organizations", deps.setSignInRuleOrganizations)
				r.Delete("/signin-rules/{id}", deps.deleteSignInRule)
				r.Get("/organizations", deps.listSignInOrganizations)
			})

			r.Route("/projects/{namespace}/{slug}", func(r chi.Router) {
				r.Use(deps.resolveProjectMiddleware)

				r.Get("/", deps.getProject)
				r.Delete("/", deps.deleteProject)
				r.Post("/members", deps.addMember)
				r.Get("/members", deps.listMembers)
				r.Patch("/members/{principalID}", deps.setMemberRole)
				r.Delete("/members/{principalID}", deps.removeMember)
				r.Get("/invitations", deps.listInvitations)
				r.Post("/invitations", deps.createInvitation)
				r.Delete("/invitations/{invitationID}", deps.revokeInvitation)

				r.Get("/artifacts", deps.listArtifacts)
				r.Get("/artifacts/stat", deps.statArtifact)
				r.Get("/artifacts/history", deps.historyArtifact)
				r.Get("/artifacts/content", deps.readArtifact)
				r.Put("/artifacts/content", deps.writeArtifact)
				r.Delete("/artifacts/content", deps.deleteArtifact)

				r.Get("/events", deps.listEvents)
				r.Get("/audit", deps.queryAudit)

				// The aggregated bootstrap read model. Mounted on the project
				// itself rather than under a domain, because it is the one
				// operation that deliberately belongs to no single domain.
				r.Get("/context", deps.getContextPack)

				r.Route("/handoffs", func(r chi.Router) {
					r.Post("/", deps.createHandoff)
					r.Get("/", deps.listHandoffs)
					// Registered before "/{handoffID}": chi matches static
					// segments ahead of parameters, so "current" is not
					// swallowed as a (malformed) handoff ID.
					r.Get("/current", deps.getCurrentHandoff)
					r.Get("/{handoffID}", deps.getHandoff)
					r.Post("/{handoffID}/claim", deps.claimHandoff)
					r.Post("/{handoffID}/close", deps.closeHandoff)
				})

				// The usage ledger, summed (docs/adr/0027).
				r.Get("/usage", deps.projectUsage)

				// Plans, phases and presence (docs/adr/0022). Static segments
				// ("board", "events", "search", "overview", "items", "presence") are registered
				// before "/{planID}": chi prefers them, so none is read as an id.
				r.Route("/plans", func(r chi.Router) {
					r.Get("/board", deps.getPlanBoard)
					r.Get("/events", deps.streamPlanBoard)
					r.Get("/search", deps.searchPlans)
					r.Get("/overview", deps.getPlanOverview)
					r.Post("/presence", deps.reportPresence)
					r.Delete("/presence", deps.clearPresence)
					r.Patch("/items/{itemID}", deps.updatePlanItem)
					r.Get("/items/{itemID}/history", deps.listPlanItemHistory)
					r.Post("/", deps.createPlan)
					r.Get("/{planID}", deps.getPlan)
					r.Patch("/{planID}", deps.updatePlan)
					r.Delete("/{planID}", deps.deletePlan)
					r.Post("/{planID}/items", deps.addPlanItems)
				})
				// Memories (docs/adr/0025). "search" and "facets" are
				// registered before "/{memoryID}", as plans' static segments are.
				r.Route("/memories", func(r chi.Router) {
					r.Get("/", deps.listMemories)
					r.Post("/", deps.createMemory)
					r.Get("/search", deps.searchMemories)
					r.Get("/facets", deps.getMemoryFacets)
					// Static before "/{memoryID}". Memories are never deleted:
					// archive or supersede them (docs/adr/0045).
					r.Post("/supersessions/{supersessionID}/accept", deps.decideSupersession(true))
					r.Post("/supersessions/{supersessionID}/reject", deps.decideSupersession(false))
					r.Get("/{memoryID}", deps.getMemory)
					r.Get("/{memoryID}/related", deps.relatedMemories)
					r.Get("/{memoryID}/lineage", deps.memoryLineage)
					r.Get("/{memoryID}/versions", deps.memoryVersions)
					r.Patch("/{memoryID}", deps.updateMemory)
					r.Post("/{memoryID}/status", deps.setMemoryStatus)
					r.Post("/{memoryID}/supersede", deps.supersedeMemory)
				})
				// The idea stack (docs/adr/0026). "claim-next" is static and
				// registered before "/{ideaID}" for the same reason as above.
				r.Route("/ideas", func(r chi.Router) {
					r.Post("/", deps.createIdea)
					r.Get("/", deps.listIdeas)
					r.Post("/claim-next", deps.claimNextIdea)
					r.Get("/{ideaID}", deps.getIdea)
					r.Patch("/{ideaID}", deps.updateIdea)
					r.Post("/{ideaID}/claim", deps.ideaAction((*ideas.Service).Claim))
					r.Post("/{ideaID}/renew", deps.ideaAction((*ideas.Service).Renew))
					r.Post("/{ideaID}/release", deps.ideaAction((*ideas.Service).Release))
					r.Post("/{ideaID}/propose", deps.proposeIdea)
					r.Post("/{ideaID}/accept", deps.ideaAction((*ideas.Service).Accept))
					r.Post("/{ideaID}/reject", deps.rejectIdea)
					r.Post("/{ideaID}/withdraw", deps.ideaAction((*ideas.Service).Withdraw))
				})
				// Messages to agents mid-work (docs/adr/0032): send, and what
				// the caller sent with who received it.
				r.Post("/messages", deps.sendMessage)
				r.Get("/messages", deps.listSentMessages)
				r.Get("/changes", deps.projectChanges)
				r.Get("/export", deps.exportProject)
				r.Route("/phases", func(r chi.Router) {
					r.Post("/", deps.createPhase)
					r.Patch("/{phaseID}", deps.updatePhase)
					r.Delete("/{phaseID}", deps.deletePhase)
				})

				r.Route("/conversations", func(r chi.Router) {
					r.Post("/", deps.createConversation)
					r.Get("/", deps.listConversations)
					r.Route("/{conversationID}", func(r chi.Router) {
						r.Post("/sessions", deps.createExternalSession)
						r.Post("/objects", deps.appendHistoryObject)
						r.Get("/objects", deps.listHistoryObjects)
						r.Get("/lineage", deps.getLineage)
					})
				})

				r.Post("/skills/install", deps.installSkill)
				r.Post("/skills/override", deps.overrideSkill)
				r.Post("/skills/pin", deps.pinSkillBinding)
				r.Post("/skills/unpin", deps.unpinSkillBinding)
				r.Get("/skills/effective", deps.listEffectiveSkills)

				r.Get("/gates/bindings", deps.listGateBindings)
				r.Post("/gates/bindings", deps.bindGate)
				r.Delete("/gates/bindings", deps.unbindGate)

				r.Post("/secrets", deps.createSecret)
				r.Get("/secrets", deps.listSecrets)
				r.Delete("/secrets/{name}", deps.deleteSecret)
			})
		})
	})

	if deps.WebFS != nil {
		r.NotFound(spaHandler(deps.WebFS).ServeHTTP)
	}

	return r
}
