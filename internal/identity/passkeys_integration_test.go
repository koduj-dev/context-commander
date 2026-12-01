package identity_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
	"github.com/koduj-dev/context-commander/internal/dbtest"
	"github.com/koduj-dev/context-commander/internal/identity"
	"github.com/koduj-dev/context-commander/internal/identity/passkeytest"
)

const passkeyOrigin = "https://cc.example.test" //nolint:gosec // G101: an origin, not a credential

type passkeyFixture struct {
	t        *testing.T
	ctx      context.Context
	owner    *db.Pool
	app      *db.Pool
	passkeys *identity.Passkeys
}

func newPasskeyFixture(t *testing.T) *passkeyFixture {
	t.Helper()
	dsns := dbtest.New(t)
	ctx := context.Background()
	owner, err := db.NewPool(ctx, dsns.Owner)
	if err != nil {
		t.Fatal(err)
	}
	// The server's own role, so the grants are what is tested.
	app, err := db.NewPool(ctx, dsns.App)
	if err != nil {
		t.Fatal(err)
	}
	pk, err := identity.NewPasskeys(app, identity.PasskeyConfig{PublicURL: passkeyOrigin})
	if err != nil {
		t.Fatal(err)
	}
	return &passkeyFixture{t: t, ctx: ctx, owner: owner, app: app, passkeys: pk}
}

func (f *passkeyFixture) session(principal uuid.UUID, m identity.SignInMethod) *uuid.UUID {
	f.t.Helper()
	_, cred, err := identity.IssueSession(f.ctx, f.app, principal, m)
	if err != nil {
		f.t.Fatal(err)
	}
	return &cred.ID
}

// register gives principal a passkey on a fresh authenticator.
func (f *passkeyFixture) register(principal uuid.UUID, client *uuid.UUID, name string) (*passkeytest.Authenticator, identity.Passkey) {
	f.t.Helper()
	dev := passkeytest.New(passkeyOrigin)
	k, err := f.tryRegister(dev, principal, client, name)
	if err != nil {
		f.t.Fatalf("register: %v", err)
	}
	return dev, k
}

func (f *passkeyFixture) tryRegister(dev *passkeytest.Authenticator, principal uuid.UUID, client *uuid.UUID, name string) (identity.Passkey, error) {
	ceremony, creation, err := f.passkeys.BeginRegistration(f.ctx, principal, client)
	if err != nil {
		return identity.Passkey{}, err
	}
	answer, err := dev.Create(mustMarshal(f.t, creation))
	if err != nil {
		f.t.Fatal(err)
	}
	return f.passkeys.FinishRegistration(f.ctx, principal, client, ceremony, name, answer)
}

// login runs a whole sign-in with dev and returns the result.
func (f *passkeyFixture) login(dev *passkeytest.Authenticator) (identity.Principal, string, error) {
	f.t.Helper()
	ceremony, answer := f.answer(dev)
	p, _, detail, err := f.passkeys.FinishLogin(f.ctx, ceremony, answer)
	return p, detail, err
}

func (f *passkeyFixture) answer(dev *passkeytest.Authenticator) (uuid.UUID, []byte) {
	f.t.Helper()
	ceremony, assertion, err := f.passkeys.BeginLogin(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	answer, err := dev.Get(mustMarshal(f.t, assertion))
	if err != nil {
		f.t.Fatal(err)
	}
	return ceremony, answer
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// A passkey is registered by the person signed in themselves and signs that
// person in; its answer is good once, from this origin, with the person
// verified, from a key that was not copied.
func TestPasskeys(t *testing.T) {
	f := newPasskeyFixture(t)
	alice := seedUserWithPassword(t, f.ctx, f.owner, "pk-alice@example.test", "correct horse battery staple")
	bob := seedUserWithPassword(t, f.ctx, f.owner, "pk-bob@example.test", "correct horse battery staple")
	aliceSession := f.session(alice, identity.SignInPassword)

	t.Run("a token, or a session from one, cannot register a passkey", func(t *testing.T) {
		var tok uuid.UUID
		if err := db.WithoutPrincipal(f.ctx, f.app, func(tx pgx.Tx) error {
			_, c, err := identity.NewStore().IssueToken(f.ctx, tx, alice, "cli", nil)
			tok = c.ID
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for name, client := range map[string]*uuid.UUID{
			"token": &tok, "token session": f.session(alice, identity.SignInToken), "no credential": nil,
		} {
			if _, _, err := f.passkeys.BeginRegistration(f.ctx, alice, client); !errors.Is(err, identity.ErrPasskeyNeedsPerson) {
				t.Errorf("begin from a %s: %v", name, err)
			}
		}
		// Nor finish a ceremony a person began.
		ceremony, creation, err := f.passkeys.BeginRegistration(f.ctx, alice, aliceSession)
		if err != nil {
			t.Fatal(err)
		}
		answer, _ := passkeytest.New(passkeyOrigin).Create(mustMarshal(t, creation))
		if _, err := f.passkeys.FinishRegistration(f.ctx, alice, f.session(alice, identity.SignInToken), ceremony, "sneaky", answer); !errors.Is(err, identity.ErrPasskeyNeedsPerson) {
			t.Errorf("finish from a token session: %v", err)
		}
	})

	dev, key := f.register(alice, aliceSession, "  Alice's laptop  ")
	if key.Name != "Alice's laptop" {
		t.Errorf("name = %q, want it trimmed", key.Name)
	}

	t.Run("it signs the person in", func(t *testing.T) {
		p, detail, err := f.login(dev)
		if err != nil {
			t.Fatalf("login: %v (%s)", err, detail)
		}
		if p.ID != alice {
			t.Errorf("signed in as %s, want alice %s", p.ID, alice)
		}
		keys, err := identity.ListPasskeys(f.ctx, f.app, alice)
		if err != nil || len(keys) != 1 || keys[0].LastUsedAt == nil {
			t.Errorf("after use: %+v, %v", keys, err)
		}
	})

	t.Run("an answer is good once", func(t *testing.T) {
		ceremony, answer := f.answer(dev)
		if _, _, _, err := f.passkeys.FinishLogin(f.ctx, ceremony, answer); err != nil {
			t.Fatalf("first use: %v", err)
		}
		if _, _, detail, err := f.passkeys.FinishLogin(f.ctx, ceremony, answer); !errors.Is(err, identity.ErrPasskeyFailed) || !strings.Contains(detail, "no such ceremony") {
			t.Errorf("replay: %v (%s), want ErrPasskeyFailed for a spent ceremony", err, detail)
		}
	})

	t.Run("a malformed answer still spends the challenge", func(t *testing.T) {
		ceremony, answer := f.answer(dev)
		if _, _, _, err := f.passkeys.FinishLogin(f.ctx, ceremony, []byte(`{"id":"nonsense"}`)); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Fatalf("malformed: %v", err)
		}
		if _, _, _, err := f.passkeys.FinishLogin(f.ctx, ceremony, answer); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("a good answer after a bad one on the same challenge: %v", err)
		}
	})

	t.Run("an expired challenge cannot be answered", func(t *testing.T) {
		ceremony, answer := f.answer(dev)
		if err := db.WithoutPrincipal(f.ctx, f.owner, func(tx pgx.Tx) error {
			_, err := tx.Exec(f.ctx, `UPDATE passkey_ceremonies SET expires_at = now() - interval '1 second' WHERE id = $1`, ceremony)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if _, _, detail, err := f.passkeys.FinishLogin(f.ctx, ceremony, answer); !errors.Is(err, identity.ErrPasskeyFailed) || !strings.Contains(detail, "no such ceremony") {
			t.Errorf("expired: %v (%s)", err, detail)
		}
	})

	t.Run("an answer for another challenge does not verify", func(t *testing.T) {
		_, answer := f.answer(dev)
		other, _, err := f.passkeys.BeginLogin(f.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := f.passkeys.FinishLogin(f.ctx, other, answer); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("crossed challenge: %v", err)
		}
	})

	t.Run("a phishing page's answer does not verify", func(t *testing.T) {
		dev.Origin = "https://cc.example.test.evil.example"
		defer func() { dev.Origin = passkeyOrigin }()
		if _, _, err := f.login(dev); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("wrong origin: %v", err)
		}
	})

	t.Run("a signature for another site does not verify", func(t *testing.T) {
		dev.RPID = "evil.example"
		defer func() { dev.RPID = "" }()
		if _, _, err := f.login(dev); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("wrong relying party: %v", err)
		}
	})

	t.Run("a device that did not verify the person is refused", func(t *testing.T) {
		dev.SkipUserVerification = true
		defer func() { dev.SkipUserVerification = false }()
		if _, _, err := f.login(dev); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("no user verification: %v", err)
		}
	})

	t.Run("a passkey nobody registered is refused", func(t *testing.T) {
		stranger := passkeytest.New(passkeyOrigin)
		if _, err := stranger.Create(mustMarshal(t, map[string]any{"publicKey": map[string]any{
			"challenge": "AAAA", "rp": map[string]string{"id": "cc.example.test"},
			"user": map[string]string{"id": "AAECAwQFBgcICQoLDA0ODw"}}})); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.login(stranger); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("unregistered: %v", err)
		}
	})

	t.Run("a key whose counter goes backwards is a copy, and is refused", func(t *testing.T) {
		copied, _ := f.register(alice, aliceSession, "counting key")
		copied.Counter = 5
		if _, _, err := f.login(copied); err != nil {
			t.Fatalf("counter 5: %v", err)
		}
		copied.Counter = 3
		if _, _, err := f.login(copied); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("counter went back: %v", err)
		}
	})

	t.Run("the same device cannot be registered twice", func(t *testing.T) {
		if _, err := f.tryRegister(dev, alice, aliceSession, "again"); err == nil {
			t.Error("registered the same credential twice")
		}
	})

	t.Run("one person cannot finish another's registration", func(t *testing.T) {
		ceremony, creation, err := f.passkeys.BeginRegistration(f.ctx, alice, aliceSession)
		if err != nil {
			t.Fatal(err)
		}
		answer, _ := passkeytest.New(passkeyOrigin).Create(mustMarshal(t, creation))
		if _, err := f.passkeys.FinishRegistration(f.ctx, bob, f.session(bob, identity.SignInPassword), ceremony, "stolen", answer); !errors.Is(err, identity.ErrPasskeyRegistration) {
			t.Errorf("bob finishing alice's ceremony: %v", err)
		}
		// And bob's attempt did not use it up: alice still can.
		if _, err := f.passkeys.FinishRegistration(f.ctx, alice, aliceSession, ceremony, "mine", answer); err != nil {
			t.Errorf("alice finishing her own ceremony after bob tried: %v", err)
		}
	})

	t.Run("a name is 1 to 64 characters", func(t *testing.T) {
		for _, name := range []string{"", "   ", string(make([]rune, 65))} {
			if _, err := f.tryRegister(passkeytest.New(passkeyOrigin), alice, aliceSession, name); !errors.Is(err, identity.ErrPasskeyName) {
				t.Errorf("name %q: %v", name, err)
			}
		}
	})

	t.Run("an answer claiming another account does not verify", func(t *testing.T) {
		bobID := uuid.Nil
		if err := db.WithoutPrincipal(f.ctx, f.owner, func(tx pgx.Tx) error {
			return tx.QueryRow(f.ctx, `SELECT user_id FROM principals WHERE id = $1`, bob).Scan(&bobID)
		}); err != nil {
			t.Fatal(err)
		}
		dev.UserHandle = bobID[:]
		defer func() { dev.UserHandle = nil }()
		if p, _, err := f.login(dev); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("alice's passkey under bob's handle: signed in as %v, err %v", p.ID, err)
		}
	})

	t.Run("registration needs the device to verify the person, on this site", func(t *testing.T) {
		for name, tweak := range map[string]func(*passkeytest.Authenticator){
			"no user verification": func(a *passkeytest.Authenticator) { a.SkipUserVerification = true },
			"another origin":       func(a *passkeytest.Authenticator) { a.Origin = "https://phish.example" },
			"another site":         func(a *passkeytest.Authenticator) { a.RPID = "phish.example" },
		} {
			bad := passkeytest.New(passkeyOrigin)
			tweak(bad)
			if _, err := f.tryRegister(bad, alice, aliceSession, name); !errors.Is(err, identity.ErrPasskeyRegistration) {
				t.Errorf("%s: %v, want ErrPasskeyRegistration", name, err)
			}
		}
	})

	t.Run("a failed registration spends its challenge", func(t *testing.T) {
		ceremony, creation, err := f.passkeys.BeginRegistration(f.ctx, alice, aliceSession)
		if err != nil {
			t.Fatal(err)
		}
		good, _ := passkeytest.New(passkeyOrigin).Create(mustMarshal(t, creation))
		if _, err := f.passkeys.FinishRegistration(f.ctx, alice, aliceSession, ceremony, "x", []byte(`{}`)); !errors.Is(err, identity.ErrPasskeyRegistration) {
			t.Fatalf("malformed: %v", err)
		}
		if _, err := f.passkeys.FinishRegistration(f.ctx, alice, aliceSession, ceremony, "x", good); !errors.Is(err, identity.ErrPasskeyRegistration) {
			t.Errorf("a good answer after a failed one on the same challenge: %v", err)
		}
	})

	t.Run("open challenges are capped", func(t *testing.T) {
		f.passkeys.MaxOpenLogins = 2
		defer func() { f.passkeys.MaxOpenLogins = identity.MaxOpenLoginCeremonies }()
		if err := db.WithoutPrincipal(f.ctx, f.owner, func(tx pgx.Tx) error {
			_, err := tx.Exec(f.ctx, `DELETE FROM passkey_ceremonies`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if _, _, err := f.passkeys.BeginLogin(f.ctx); err != nil {
				t.Fatalf("login %d: %v", i, err)
			}
		}
		if _, _, err := f.passkeys.BeginLogin(f.ctx); !errors.Is(err, identity.ErrPasskeyBusy) {
			t.Errorf("a third open sign-in: %v, want ErrPasskeyBusy", err)
		}
		carol := seedUserWithPassword(t, f.ctx, f.owner, "pk-carol@example.test", "correct horse battery staple")
		carolSession := f.session(carol, identity.SignInPassword)
		for i := 0; i < 5; i++ {
			if _, _, err := f.passkeys.BeginRegistration(f.ctx, carol, carolSession); err != nil {
				t.Fatalf("registration %d: %v", i, err)
			}
		}
		if _, _, err := f.passkeys.BeginRegistration(f.ctx, carol, carolSession); !errors.Is(err, identity.ErrPasskeyBusy) {
			t.Errorf("a sixth open registration: %v, want ErrPasskeyBusy", err)
		}
	})

	t.Run("a session is not issued for a passkey removed after it verified", func(t *testing.T) {
		gone, k := f.register(alice, aliceSession, "about to go")
		if err := identity.DeletePasskey(f.ctx, f.app, alice, aliceSession, k.ID); err != nil {
			t.Fatal(err)
		}
		if _, _, err := identity.IssueSessionFromPasskey(f.ctx, f.app, alice, gone.CredentialID()); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("session for a removed passkey: %v", err)
		}
	})

	t.Run("twenty passkeys at most, counted when each is finished", func(t *testing.T) {
		dave := seedUserWithPassword(t, f.ctx, f.owner, "pk-dave@example.test", "correct horse battery staple")
		daveSession := f.session(dave, identity.SignInPassword)
		for i := 0; i < 19; i++ {
			f.register(dave, daveSession, "key")
		}
		type pending struct {
			ceremony uuid.UUID
			answer   []byte
		}
		var two []pending
		for i := 0; i < 2; i++ {
			c, creation, err := f.passkeys.BeginRegistration(f.ctx, dave, daveSession)
			if err != nil {
				t.Fatal(err)
			}
			a, _ := passkeytest.New(passkeyOrigin).Create(mustMarshal(t, creation))
			two = append(two, pending{c, a})
		}
		if _, err := f.passkeys.FinishRegistration(f.ctx, dave, daveSession, two[0].ceremony, "twentieth", two[0].answer); err != nil {
			t.Fatalf("the twentieth: %v", err)
		}
		if _, err := f.passkeys.FinishRegistration(f.ctx, dave, daveSession, two[1].ceremony, "twenty-first", two[1].answer); !errors.Is(err, identity.ErrPasskeyRegistration) {
			t.Errorf("the twenty-first: %v", err)
		}
	})

	t.Run("removing one takes the person, and only their own", func(t *testing.T) {
		if err := identity.DeletePasskey(f.ctx, f.app, alice, f.session(alice, identity.SignInToken), key.ID); !errors.Is(err, identity.ErrPasskeyNeedsPerson) {
			t.Errorf("from a token session: %v", err)
		}
		if err := identity.DeletePasskey(f.ctx, f.app, bob, f.session(bob, identity.SignInPassword), key.ID); !errors.Is(err, identity.ErrNotFound) {
			t.Errorf("bob removing alice's: %v", err)
		}
		if err := identity.DeletePasskey(f.ctx, f.app, alice, aliceSession, key.ID); err != nil {
			t.Fatalf("alice removing her own: %v", err)
		}
		if _, _, err := f.login(dev); !errors.Is(err, identity.ErrPasskeyFailed) {
			t.Errorf("a removed passkey still signs in: %v", err)
		}
	})
}

func TestPasskeyConfig(t *testing.T) {
	for _, bad := range []string{"", "cc.example.test", "ftp://cc.example.test", "http://cc.example.test"} {
		if _, err := identity.NewPasskeys(nil, identity.PasskeyConfig{PublicURL: bad}); err == nil {
			t.Errorf("public URL %q accepted", bad)
		}
	}
	for url, rp := range map[string]string{
		"https://cc.example.test":      "cc.example.test",
		"https://cc.example.test:8443": "cc.example.test",
		"http://localhost:8490":        "localhost",
	} {
		pk, err := identity.NewPasskeys(nil, identity.PasskeyConfig{PublicURL: url})
		if err != nil || pk.RPID != rp {
			t.Errorf("%s: rp %q, err %v; want %q", url, pk.RPID, err, rp)
		}
	}
}
