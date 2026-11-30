package http_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

// A personal agent: created by a person in the interface, never by a token;
// acts as that person wherever they have access and nowhere else; what it
// writes names it; revoking it ends it.
func TestPersonalAgentsOverHTTP(t *testing.T) {
	f := newFixture(t)
	alice := f.newUserWithToken("pa-alice@example.test")
	bob := f.newUserWithToken("pa-bob@example.test")
	f.createProject(alice, "pa-alice/work", "Work")
	f.createProject(bob, "pa-bob/private", "Private")
	add, _ := json.Marshal(map[string]string{"principal_id": f.principalIDOf(bob), "role": "CONTRIBUTOR"})
	f.mustDo(http.MethodPost, "/v1/projects/pa-alice/work/members", alice, add, http.StatusNoContent, "add bob")
	cookie := f.signIn(alice)

	f.mustDo(http.MethodPost, "/v1/me/agents", alice, []byte(`{"name":"ClaudeAisrv"}`), http.StatusForbidden, "created with a token")
	if r := f.cookieDo(http.MethodPost, "/v1/me/agents", cookie, `{"name":"  "}`); r.status != http.StatusBadRequest {
		t.Errorf("no name: %d %s", r.status, r.body)
	}
	r := f.cookieDo(http.MethodPost, "/v1/me/agents", cookie, `{"name":"ClaudeAisrv"}`)
	if r.status != http.StatusCreated {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	var agent struct {
		ID, Name, Token string
	}
	mustJSON(t, []byte(r.body), &agent)
	if agent.Token == "" || agent.Name != "ClaudeAisrv" {
		t.Fatalf("agent %+v", agent)
	}
	if r := f.cookieDo(http.MethodPost, "/v1/me/agents", cookie, `{"name":"claudeaisrv"}`); r.status != http.StatusConflict {
		t.Errorf("the same name again: %d %s", r.status, r.body)
	}

	var list struct {
		Items []struct{ ID, Name string } `json:"items"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/me/agents", alice, nil, http.StatusOK, "list"), &list)
	if len(list.Items) != 1 || list.Items[0].ID != agent.ID {
		t.Errorf("agents %+v", list.Items)
	}
	var tokens []struct {
		ID string `json:"id"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/me/tokens", alice, nil, http.StatusOK, "tokens"), &tokens)
	for _, tk := range tokens {
		if tk.ID == agent.ID {
			t.Error("the agent is listed among plain tokens")
		}
	}

	// It acts as alice: where she is a member, and only there.
	var me struct {
		PrincipalID string `json:"principal_id"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/me", agent.Token, nil, http.StatusOK, "me as the agent"), &me)
	if me.PrincipalID != f.principalIDOf(alice) {
		t.Errorf("the agent is principal %s", me.PrincipalID)
	}
	f.mustDo(http.MethodPost, "/v1/me/agents", agent.Token, []byte(`{"name":"child"}`), http.StatusForbidden, "an agent minting an agent")
	f.mustDo(http.MethodGet, "/v1/projects/pa-bob/private", agent.Token, nil, http.StatusNotFound, "a project alice is not in")

	var start changesJSON
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/projects/pa-alice/work/changes", bob, nil, http.StatusOK, "bob's starting point"), &start)
	f.mustDo(http.MethodPost, "/v1/projects/pa-alice/work/memories/", agent.Token, []byte(`{"title":"Found it"}`), http.StatusCreated, "memory by the agent")

	var memories struct {
		Items []struct {
			Title          string `json:"title"`
			CreatedBy      string `json:"created_by"`
			CreatedByAgent string `json:"created_by_agent"`
		} `json:"items"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/projects/pa-alice/work/memories/", bob, nil, http.StatusOK, "memories"), &memories)
	if len(memories.Items) != 1 || memories.Items[0].CreatedByAgent != "ClaudeAisrv" || memories.Items[0].CreatedBy != f.principalIDOf(alice) {
		t.Errorf("memories %+v", memories.Items)
	}
	var feed struct {
		Items []struct {
			ByName  string `json:"by_name"`
			ByAgent string `json:"by_agent"`
		} `json:"items"`
	}
	mustJSON(t, f.mustDo(http.MethodGet, "/v1/projects/pa-alice/work/changes?since="+url.QueryEscape(start.Now), bob, nil, http.StatusOK, "changes"), &feed)
	if len(feed.Items) != 1 || feed.Items[0].ByAgent != "ClaudeAisrv" || feed.Items[0].ByName == "" {
		t.Errorf("changes %+v", feed.Items)
	}

	f.mustDo(http.MethodDelete, "/v1/me/agents/"+agent.ID, alice, nil, http.StatusNoContent, "revoke")
	f.mustDo(http.MethodGet, "/v1/me", agent.Token, nil, http.StatusUnauthorized, "a revoked agent")
	f.mustDo(http.MethodDelete, "/v1/me/agents/"+agent.ID, alice, nil, http.StatusNotFound, "revoke twice")
}
