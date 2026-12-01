package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/identity"
)

// Only a sign-in that proves the person passes the checks that need a
// person (docs/adr/0046). A session exchanged for the person's own token
// works for everything else, but whoever holds the token, an agent included,
// can make one, so it cannot approve, accept, delete or create an agent, and
// it cannot give a password-less account its first password either.
func TestOnlyASignInPassesForAPerson(t *testing.T) {
	f := newFixture(t)
	alice := f.newUserWithToken("psi-alice@example.test")

	var me struct {
		SignedInWith     string `json:"signed_in_with"`
		SignedInAsPerson bool   `json:"signed_in_as_person"`
	}
	tokenSession := f.signInWithToken(alice)
	mustJSON(t, []byte(f.cookieDo(http.MethodGet, "/v1/me", tokenSession, "").body), &me)
	if me.SignedInWith != "token" || me.SignedInAsPerson {
		t.Errorf("/me from a token session = %+v, want token and not a person", me)
	}

	// It works for ordinary reads.
	if r := f.cookieDo(http.MethodGet, "/v1/me/projects", tokenSession, ""); r.status != http.StatusOK {
		t.Errorf("a token session reading: %d %s", r.status, r.body)
	}
	// It cannot create a personal agent, which would be a credential the
	// token's holder controls.
	r := f.cookieDo(http.MethodPost, "/v1/me/agents", tokenSession, `{"name":"sneaky"}`)
	if r.status != http.StatusForbidden || !strings.Contains(r.body, "needs_person") {
		t.Errorf("a token session creating an agent: %d %s, want 403 needs_person", r.status, r.body)
	}
	// It cannot give a password-less account a password, which would lead
	// to a session that does pass.
	first, _ := json.Marshal(map[string]string{"new_password": "an agent's chosen password"}) //nolint:gosec // G101: test fixture
	for name, do := range map[string]func() reply{
		"token session": func() reply { return f.cookieDo(http.MethodPut, "/v1/me/password", tokenSession, string(first)) },
		"token":         func() reply { return f.bearer(http.MethodPut, "/v1/me/password", alice, string(first)) },
	} {
		if r := do(); r.status != http.StatusForbidden || !strings.Contains(r.body, "needs_person") {
			t.Errorf("first password from a %s: %d %s, want 403 needs_person", name, r.status, r.body)
		}
	}
	if r := f.post("/v1/auth/password", `{"email":"psi-alice@example.test","password":"an agent's chosen password"}`); r.sessionCookie() != nil {
		t.Fatal("a refused first password signs in anyway")
	}

	// A password sign-in is the person.
	person := f.signIn(alice)
	me.SignedInWith, me.SignedInAsPerson = "", false
	mustJSON(t, []byte(f.cookieDo(http.MethodGet, "/v1/me", person, "").body), &me)
	if me.SignedInWith != "password" || !me.SignedInAsPerson {
		t.Errorf("/me from a password session = %+v, want password and a person", me)
	}
	if r := f.cookieDo(http.MethodPost, "/v1/me/agents", person, `{"name":"claude-laptop"}`); r.status != http.StatusCreated {
		t.Errorf("a person creating an agent: %d %s", r.status, r.body)
	}
	// And a token itself is no session at all.
	var tokenMe struct {
		SignedInWith     *string `json:"signed_in_with"`
		SignedInAsPerson bool    `json:"signed_in_as_person"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/me", alice, nil, http.StatusOK, "/me with a token"), &tokenMe)
	if tokenMe.SignedInWith != nil || tokenMe.SignedInAsPerson {
		t.Errorf("/me with a token = %+v, want neither", tokenMe)
	}
}

// An administrator resetting a password may also end the person's sessions
// and revoke their tokens and agents. It is a choice: without it, they all
// keep working.
func TestAPasswordResetCanRevokeEverything(t *testing.T) {
	f := newFixture(t)
	admin := f.newInstallationAdminToken("rst-admin@example.test")
	adminSession := f.signIn(admin)
	bob := f.newUserWithToken("rst-bob@example.test")
	bobUser := f.userIDByEmail("rst-bob@example.test")
	bobSession := f.signIn(bob)
	var agent struct {
		Token string `json:"token"`
	}
	mustJSON(t, []byte(f.cookieDo(http.MethodPost, "/v1/me/agents", bobSession, `{"name":"bob-laptop"}`).body), &agent)

	reset := func(revoke bool) reply {
		body, _ := json.Marshal(map[string]any{"password": "a temporary passphrase", "revoke_credentials": revoke})
		return f.cookieDo(http.MethodPut, "/v1/installation/users/"+bobUser+"/password", adminSession, string(body))
	}
	works := func(name string, want bool) {
		t.Helper()
		var status int
		if name == "session" {
			status = f.cookieDo(http.MethodGet, "/v1/me", bobSession, "").status
		} else {
			tok := map[string]string{"token": bob, "agent": agent.Token}[name]
			status = f.bearer(http.MethodGet, "/v1/me", tok, "").status
		}
		if got := status == http.StatusOK; got != want {
			t.Errorf("bob's %s works = %v (status %d), want %v", name, got, status, want)
		}
	}

	if r := reset(false); r.status != http.StatusOK || !strings.Contains(r.body, `"revoked_credentials":0`) {
		t.Fatalf("reset without revoking: %d %s", r.status, r.body)
	}
	works("token", true)
	works("agent", true)
	works("session", true)

	var out struct {
		Revoked int `json:"revoked_credentials"`
	}
	r := reset(true)
	mustJSON(t, []byte(r.body), &out)
	if r.status != http.StatusOK || out.Revoked != 3 {
		t.Fatalf("reset revoking: %d %s, want 3 revoked (token, agent, session)", r.status, r.body)
	}
	works("token", false)
	works("agent", false)
	works("session", false)
	if r := f.cookieDo(http.MethodGet, "/v1/me", adminSession, ""); r.status != http.StatusOK {
		t.Errorf("the administrator's own session after the reset: %d", r.status)
	}
}

// bearer sends a request with a token, returning the reply.
func (f *fixture) bearer(method, path, token, body string) reply {
	f.t.Helper()
	req := f.request(method, path, body)
	req.Header.Set("Authorization", "Bearer "+token)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return f.send(req)
}

// A password-less account signed in through single sign-on is the person,
// and may set its first password.
func TestAFirstPasswordFromASingleSignOnSession(t *testing.T) {
	f := newFixture(t)
	f.newUserWithToken("psi-sso@example.test")
	var principalID uuid.UUID
	if err := db.WithoutPrincipal(context.Background(), f.ownerPool, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`SELECT p.id FROM principals p JOIN users u ON u.id = p.user_id WHERE u.email = $1`,
			"psi-sso@example.test").Scan(&principalID)
	}); err != nil {
		t.Fatal(err)
	}
	token, _, err := identity.IssueSession(context.Background(), f.ownerPool, principalID, identity.SignInOIDC)
	if err != nil {
		t.Fatal(err)
	}
	cookie := &http.Cookie{Name: "cc_session", Value: token}                            //nolint:gosec // G124: a request cookie in a test, not one the server sets
	body, _ := json.Marshal(map[string]string{"new_password": "my own first password"}) //nolint:gosec // G101: test fixture
	if r := f.cookieDo(http.MethodPut, "/v1/me/password", cookie, string(body)); r.status != http.StatusNoContent {
		t.Fatalf("first password from an oidc session: %d %s", r.status, r.body)
	}
	if r := f.post("/v1/auth/password", `{"email":"psi-sso@example.test","password":"my own first password"}`); r.sessionCookie() == nil {
		t.Errorf("signing in with the new password: %d %s", r.status, r.body)
	}
}
