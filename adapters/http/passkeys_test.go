package http_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	cchttp "github.com/koduj-dev/context-commander/adapters/http"
	"github.com/koduj-dev/context-commander/internal/identity"
	"github.com/koduj-dev/context-commander/internal/identity/passkeytest"
	"github.com/koduj-dev/context-commander/internal/ratelimit"
)

const httpPasskeyOrigin = "https://cc.example.test" //nolint:gosec // G101: an origin, not a credential

func newPasskeyFixture(t *testing.T) *fixture {
	t.Helper()
	return newFixtureWithDeps(t, nil, ratelimit.Limits{}, func(d *cchttp.Deps) {
		pk, err := identity.NewPasskeys(d.Pool, identity.PasskeyConfig{PublicURL: httpPasskeyOrigin})
		if err != nil {
			t.Fatal(err)
		}
		d.Passkeys = pk
	})
}

type ceremonyJSON struct {
	Ceremony string          `json:"ceremony"`
	Options  json.RawMessage `json:"options"`
}

// The whole loop over HTTP: a person adds a passkey in the interface, signs
// in with it, and that session is the person. A session from a token can do
// none of the adding or removing.
func TestPasskeysOverHTTP(t *testing.T) {
	f := newPasskeyFixture(t)
	alice := f.newUserWithToken("pkh-alice@example.test")

	var methods struct {
		Methods []struct{ Kind string } `json:"methods"`
	}
	mustJSON(t, []byte(f.request2(http.MethodGet, "/v1/auth/methods", "").body), &methods)
	found := false
	for _, m := range methods.Methods {
		found = found || m.Kind == "passkey"
	}
	if !found {
		t.Errorf("auth methods %+v do not offer passkeys", methods.Methods)
	}

	tokenSession := f.signInWithToken(alice)
	if r := f.cookieDo(http.MethodPost, "/v1/me/passkeys/begin", tokenSession, ""); r.status != http.StatusForbidden || !strings.Contains(r.body, "needs_person") {
		t.Errorf("begin from a token session: %d %s", r.status, r.body)
	}

	person := f.signIn(alice)
	r := f.cookieDo(http.MethodPost, "/v1/me/passkeys/begin", person, "")
	var reg ceremonyJSON
	mustJSON(t, []byte(r.body), &reg)
	if r.status != http.StatusOK || reg.Ceremony == "" {
		t.Fatalf("begin registration: %d %s", r.status, r.body)
	}
	dev := passkeytest.New(httpPasskeyOrigin)
	created, err := dev.Create(reg.Options)
	if err != nil {
		t.Fatal(err)
	}
	finish, _ := json.Marshal(map[string]any{"ceremony": reg.Ceremony, "name": "YubiKey", "credential": json.RawMessage(created)})
	r = f.cookieDo(http.MethodPost, "/v1/me/passkeys", person, string(finish))
	var key struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	mustJSON(t, []byte(r.body), &key)
	if r.status != http.StatusCreated || key.Name != "YubiKey" {
		t.Fatalf("finish registration: %d %s", r.status, r.body)
	}
	// A replay of the same registration finds its ceremony spent.
	if r := f.cookieDo(http.MethodPost, "/v1/me/passkeys", person, string(finish)); r.status != http.StatusBadRequest {
		t.Errorf("replayed registration: %d %s", r.status, r.body)
	}

	// Sign in with it, from a browser holding nothing.
	signIn := func() reply {
		t.Helper()
		r := f.post("/v1/auth/passkey/begin", "")
		var c ceremonyJSON
		mustJSON(t, []byte(r.body), &c)
		if r.status != http.StatusOK {
			t.Fatalf("begin sign-in: %d %s", r.status, r.body)
		}
		answer, err := dev.Get(c.Options)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"ceremony": c.Ceremony, "credential": json.RawMessage(answer)})
		return f.post("/v1/auth/passkey/finish", string(body))
	}
	in := signIn()
	cookie := in.sessionCookie()
	if in.status != http.StatusOK || cookie == nil {
		t.Fatalf("passkey sign-in: %d %s", in.status, in.body)
	}
	var me struct {
		Email            string `json:"email"`
		SignedInWith     string `json:"signed_in_with"`
		SignedInAsPerson bool   `json:"signed_in_as_person"`
	}
	mustJSON(t, []byte(f.cookieDo(http.MethodGet, "/v1/me", cookie, "").body), &me)
	if me.Email != "pkh-alice@example.test" || me.SignedInWith != "passkey" || !me.SignedInAsPerson {
		t.Errorf("/me after a passkey sign-in = %+v", me)
	}
	// The passkey session is the person: it may create an agent.
	if r := f.cookieDo(http.MethodPost, "/v1/me/agents", cookie, `{"name":"from-passkey"}`); r.status != http.StatusCreated {
		t.Errorf("a passkey session creating an agent: %d %s", r.status, r.body)
	}

	var list []struct {
		ID         string  `json:"id"`
		LastUsedAt *string `json:"last_used_at"`
	}
	mustJSON(t, []byte(f.cookieDo(http.MethodGet, "/v1/me/passkeys", cookie, "").body), &list)
	if len(list) != 1 || list[0].ID != key.ID || list[0].LastUsedAt == nil {
		t.Errorf("list = %+v", list)
	}

	// A failed answer is a 401 with nothing about why.
	dev.Origin = "https://phish.example"
	if r := signIn(); r.status != http.StatusUnauthorized || r.sessionCookie() != nil || !strings.Contains(r.body, "passkey_failed") {
		t.Errorf("phished answer: %d %s", r.status, r.body)
	}
	dev.Origin = httpPasskeyOrigin

	// Removing it: not from a token session, yes from the person.
	if r := f.cookieDo(http.MethodDelete, "/v1/me/passkeys/"+key.ID, tokenSession, ""); r.status != http.StatusForbidden {
		t.Errorf("remove from a token session: %d %s", r.status, r.body)
	}
	if r := f.cookieDo(http.MethodDelete, "/v1/me/passkeys/"+key.ID, person, ""); r.status != http.StatusNoContent {
		t.Fatalf("remove: %d %s", r.status, r.body)
	}
	if r := signIn(); r.status != http.StatusUnauthorized {
		t.Errorf("a removed passkey signing in: %d %s", r.status, r.body)
	}
}

// An administrator's reset that revokes everything removes passkeys too: one
// someone else registered on a compromised account would outlive every
// revoked token.
func TestARevokingResetRemovesPasskeys(t *testing.T) {
	f := newPasskeyFixture(t)
	admin := f.newInstallationAdminToken("pkr-admin@example.test")
	bob := f.newUserWithToken("pkr-bob@example.test")
	bobUser := f.userIDByEmail("pkr-bob@example.test")
	bobSession := f.signIn(bob)

	var reg ceremonyJSON
	mustJSON(t, []byte(f.cookieDo(http.MethodPost, "/v1/me/passkeys/begin", bobSession, "").body), &reg)
	created, _ := passkeytest.New(httpPasskeyOrigin).Create(reg.Options)
	finish, _ := json.Marshal(map[string]any{"ceremony": reg.Ceremony, "name": "phone", "credential": json.RawMessage(created)})
	if r := f.cookieDo(http.MethodPost, "/v1/me/passkeys", bobSession, string(finish)); r.status != http.StatusCreated {
		t.Fatalf("register: %d %s", r.status, r.body)
	}

	body, _ := json.Marshal(map[string]any{"password": "a temporary passphrase", "revoke_credentials": true})
	r := f.cookieDo(http.MethodPut, "/v1/installation/users/"+bobUser+"/password", f.signIn(admin), string(body))
	// Bob's token, his session and his passkey.
	if r.status != http.StatusOK || !strings.Contains(r.body, `"revoked_credentials":3`) {
		t.Fatalf("revoking reset: %d %s", r.status, r.body)
	}
	var left []json.RawMessage
	mustJSON(t, []byte(f.cookieDo(http.MethodGet, "/v1/me/passkeys", f.signIn(bob), "").body), &left)
	if len(left) != 0 {
		t.Errorf("passkeys left after a revoking reset: %d", len(left))
	}
}

// Without a public URL there are no passkeys: not offered, not served.
func TestPasskeysAreOffOnlyWithoutAPublicURL(t *testing.T) {
	f := newFixture(t)
	if r := f.request2(http.MethodGet, "/v1/auth/methods", ""); strings.Contains(r.body, "passkey") {
		t.Errorf("methods offer passkeys without a public URL: %s", r.body)
	}
	if r := f.post("/v1/auth/passkey/begin", ""); r.status != http.StatusNotFound {
		t.Errorf("begin without a public URL: %d", r.status)
	}
}

// request2 sends a request with no credential.
func (f *fixture) request2(method, path, body string) reply {
	f.t.Helper()
	return f.send(f.request(method, path, body))
}
