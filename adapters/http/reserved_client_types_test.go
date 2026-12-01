package http_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
)

// No token holder can make itself a credential that passes for a person in
// the interface: "session" and "agent" are refused as client types on both
// token endpoints, and only a person's own token is exchanged for a session
// (security review, 2026-12-01).
func TestNoTokenPassesForAPerson(t *testing.T) {
	f := newFixture(t)
	alice := f.newUserWithToken("rct-alice@example.test")
	f.grantInstallationAdmin("rct-alice@example.test")
	bob := f.newUserWithToken("rct-bob@example.test")

	for _, ct := range []string{"session", "Session", " agent ", "AGENT"} {
		body, _ := json.Marshal(map[string]string{"client_type": ct})
		f.wantStatus(http.MethodPost, "/v1/me/tokens", alice, body, http.StatusBadRequest, "own token as "+ct)
		f.wantStatus(http.MethodPost, "/v1/installation/principals/"+f.principalIDOf(bob)+"/tokens", alice, body, http.StatusBadRequest, "token for bob as "+ct)
	}
	ok, _ := json.Marshal(map[string]string{"client_type": "claude-code"})
	f.wantStatus(http.MethodPost, "/v1/me/tokens", alice, ok, http.StatusCreated, "an ordinary client type")

	signIn := func(token string) reply {
		return f.post("/v1/auth/token", fmt.Sprintf(`{"token":%q}`, token))
	}
	// A person's own token still signs them in.
	if r := signIn(bob); r.sessionCookie() == nil {
		t.Fatalf("a person's token: %d %s", r.status, r.body)
	}
	// A personal agent's token does not.
	cookie := f.signIn(alice)
	r := f.cookieDo(http.MethodPost, "/v1/me/agents", cookie, `{"name":"claude-laptop"}`)
	var agent struct {
		Token string `json:"token"`
	}
	mustJSON(t, []byte(r.body), &agent)
	if r := signIn(agent.Token); r.status != http.StatusForbidden || r.sessionCookie() != nil {
		t.Errorf("a personal agent's token signing in: %d %s", r.status, r.body)
	}
	// Nor does a service principal's.
	_, spPrincipal := f.registerAgent(alice, "ci")
	var issued struct {
		Token string `json:"token"`
	}
	mustJSON(t, f.mustDo(http.MethodPost, "/v1/installation/principals/"+spPrincipal+"/tokens", alice, ok, http.StatusCreated, "service token"), &issued)
	if r := signIn(issued.Token); r.status != http.StatusForbidden || r.sessionCookie() != nil {
		t.Errorf("a service principal's token signing in: %d %s", r.status, r.body)
	}
}
