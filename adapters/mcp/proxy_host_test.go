package mcp_test

import (
	"net/http"
	"strings"
	"testing"
)

// The packaged server listens on 127.0.0.1 behind a reverse proxy that
// passes the public Host on. The SDK's DNS rebinding guard refused every
// such request with 403 "invalid Host header", so no client could connect
// through the proxy (reported against beta.9). The endpoint authenticates
// every request with a bearer token a rebinding page cannot attach, so the
// guard protects nothing here; the token is the protection.
func TestMCPAnswersThroughAReverseProxy(t *testing.T) {
	f := newFixture(t) // httptest listens on 127.0.0.1, like the package
	token := f.newUserWithToken("proxy@example.test")

	initialize := func(auth string) *http.Response {
		t.Helper()
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"proxy-test","version":"0"}}}`
		req, err := http.NewRequest(http.MethodPost, f.server.URL, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "context.example.test" // what nginx passes on
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res
	}

	if res := initialize(token); res.StatusCode != http.StatusOK {
		t.Fatalf("initialize through a proxy with a valid token = %d, want 200", res.StatusCode)
	}
	if res := initialize(""); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("initialize through a proxy without a token = %d, want 401", res.StatusCode)
	}
	if res := initialize("cc_not-a-token"); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("initialize through a proxy with a bad token = %d, want 401", res.StatusCode)
	}
}
