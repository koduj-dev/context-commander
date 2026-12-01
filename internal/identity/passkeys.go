package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/koduj-dev/context-commander/internal/db"
)

// Passkeys sign a person in without a password (docs/adr/0047). The browser
// asks the person's device, the device checks a fingerprint, face or PIN, and
// signs a challenge with a key that never leaves it. Only the public key is
// stored. A session a passkey starts proves the person (docs/adr/0046), so
// registering or removing one takes the person signed in themselves too.

var (
	// ErrPasskeyFailed is every failed passkey sign-in, whatever went wrong:
	// an unknown credential, a bad signature, a spent or expired challenge.
	// Like ErrInvalidCredentials, the caller cannot tell them apart.
	ErrPasskeyFailed = errors.New("identity: the passkey could not be verified")
	// ErrPasskeyNeedsPerson: registering or removing a passkey from a token,
	// or from a session exchanged for one.
	ErrPasskeyNeedsPerson = errors.New("identity: only a person signed in with a password, a passkey or single sign-on can add or remove a passkey")
	// ErrPasskeyName: empty, or longer than 64 characters.
	ErrPasskeyName = errors.New("identity: a passkey name is 1 to 64 characters")
	// ErrPasskeyRegistration: the device's answer to a registration did not
	// verify, or the challenge was spent, expired or someone else's.
	ErrPasskeyRegistration = errors.New("identity: the passkey could not be registered")
	// ErrPasskeyExists: this device already holds a passkey here.
	ErrPasskeyExists = errors.New("identity: this passkey is already registered")
	// ErrPasskeyBusy: too many sign-ins or registrations are waiting for an
	// answer right now. A client retries in a moment.
	ErrPasskeyBusy = errors.New("identity: too many passkey ceremonies in progress; retry shortly")
)

// MaxOpenLoginCeremonies bounds the challenges waiting for an answer across
// the installation. Beginning a sign-in needs no credential and writes a
// row, and behind a local proxy without --trusted-proxies there is no
// per-address limit, so without a cap anyone could fill the table. Ten
// thousand open sign-ins in five minutes is far beyond any real team.
const MaxOpenLoginCeremonies = 10000

// maxOpenRegistrations bounds the registrations one principal can have
// waiting, so begin cannot be used to grow the table either.
const maxOpenRegistrations = 5

// passkeyCeremonyLifetime bounds how long a challenge can be answered. Long
// enough to find a phone and touch a key; the browser's own timeout is the
// same.
const passkeyCeremonyLifetime = 5 * time.Minute

// maxPasskeysPerUser keeps one account's list, and the work a sign-in does
// over it, bounded.
const maxPasskeysPerUser = 20

// PasskeyConfig is where this installation is reached, which is what a
// passkey is bound to.
type PasskeyConfig struct {
	// PublicURL is the address people open, e.g. https://cc.example.com. Its
	// host is the relying party id and its origin the only one accepted.
	PublicURL string
	// DisplayName is what the device shows when asked to create a passkey.
	DisplayName string
}

// Passkeys runs the registration and sign-in ceremonies.
type Passkeys struct {
	pool *db.Pool
	wa   *webauthn.WebAuthn
	// RPID is the host passkeys are bound to.
	RPID string
	// MaxOpenLogins is the cap on sign-in challenges waiting for an answer;
	// MaxOpenLoginCeremonies unless a test lowers it.
	MaxOpenLogins int
}

// NewPasskeys configures passkeys for the installation at cfg.PublicURL.
func NewPasskeys(pool *db.Pool, cfg PasskeyConfig) (*Passkeys, error) {
	u, err := url.Parse(strings.TrimSpace(cfg.PublicURL))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("identity: passkeys: public URL %q is not an http(s) address", cfg.PublicURL)
	}
	// A browser allows passkeys over plain http only on localhost.
	if u.Scheme == "http" && u.Hostname() != "localhost" {
		return nil, fmt.Errorf("identity: passkeys: public URL %q must be https (browsers allow http only for localhost)", cfg.PublicURL)
	}
	name := cfg.DisplayName
	if name == "" {
		name = "Context Commander"
	}
	wa, err := webauthn.New(&webauthn.Config{
		RPID:          u.Hostname(),
		RPDisplayName: name,
		RPOrigins:     []string{u.Scheme + "://" + u.Host},
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			// A passkey: found by the device itself, so sign-in needs no
			// email typed first.
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			// The device checks the person, not only that someone touched
			// it. Without this a stolen security key would be enough.
			UserVerification: protocol.VerificationRequired,
		},
		AttestationPreference: protocol.PreferNoAttestation,
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyCeremonyLifetime, TimeoutUVD: passkeyCeremonyLifetime},
			Registration: webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyCeremonyLifetime, TimeoutUVD: passkeyCeremonyLifetime},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("identity: passkeys: %w", err)
	}
	return &Passkeys{pool: pool, wa: wa, RPID: u.Hostname(), MaxOpenLogins: MaxOpenLoginCeremonies}, nil
}

// Passkey is one registered passkey, as its owner sees it.
type Passkey struct {
	ID         uuid.UUID
	Name       string
	CreatedAt  time.Time
	LastUsedAt *time.Time
	// Synced says the passkey is backed up, e.g. in a password manager or
	// a phone's keychain, rather than bound to one device.
	Synced bool
}

// passkeyUser adapts a user and their passkeys to go-webauthn.
type passkeyUser struct {
	id          uuid.UUID
	email, name string
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte                         { b := u.id; return b[:] }
func (u passkeyUser) WebAuthnName() string                       { return u.email }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.name }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

func loadPasskeyUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (passkeyUser, error) {
	u := passkeyUser{id: userID}
	if err := tx.QueryRow(ctx, `SELECT email, display_name FROM users WHERE id = $1`, userID).
		Scan(&u.email, &u.name); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return passkeyUser{}, ErrNotFound
		}
		return passkeyUser{}, err
	}
	rows, err := tx.Query(ctx, `SELECT credential FROM passkeys WHERE user_id = $1 ORDER BY created_at`, userID)
	if err != nil {
		return passkeyUser{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return passkeyUser{}, err
		}
		var c webauthn.Credential
		if err := json.Unmarshal(raw, &c); err != nil {
			return passkeyUser{}, fmt.Errorf("identity: decode passkey: %w", err)
		}
		u.credentials = append(u.credentials, c)
	}
	return u, rows.Err()
}

// startCeremony stores a challenge and returns its id. Expired ceremonies
// are swept on the way, so the table holds only what can still be answered.
func startCeremony(ctx context.Context, tx pgx.Tx, kind string, principalID *uuid.UUID, limit int, s *webauthn.SessionData) (uuid.UUID, error) {
	if _, err := tx.Exec(ctx, `DELETE FROM passkey_ceremonies WHERE expires_at < now()`); err != nil {
		return uuid.Nil, err
	}
	// Counted up to the limit only, so the check costs the same however
	// full the table is.
	var open int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM (SELECT 1 FROM passkey_ceremonies
		  WHERE kind = $1 AND principal_id IS NOT DISTINCT FROM $2 LIMIT $3) c`,
		kind, principalID, limit).Scan(&open); err != nil {
		return uuid.Nil, err
	}
	if open >= limit {
		return uuid.Nil, ErrPasskeyBusy
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx,
		`INSERT INTO passkey_ceremonies (kind, principal_id, session, expires_at)
		 VALUES ($1, $2, $3, now() + $4::interval) RETURNING id`,
		kind, principalID, raw, fmt.Sprintf("%d seconds", int(passkeyCeremonyLifetime.Seconds())),
	).Scan(&id)
	return id, err
}

// spendCeremony takes a ceremony out of the table and returns its challenge.
// Deleting it first is what makes an answer good for one use: a replay, or
// a second answer racing the first, finds nothing.
func spendCeremony(ctx context.Context, tx pgx.Tx, id uuid.UUID, kind string, principalID *uuid.UUID) (webauthn.SessionData, bool, error) {
	var raw []byte
	err := tx.QueryRow(ctx,
		`DELETE FROM passkey_ceremonies
		 WHERE id = $1 AND kind = $2 AND expires_at >= now()
		   AND principal_id IS NOT DISTINCT FROM $3
		 RETURNING session`, id, kind, principalID,
	).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return webauthn.SessionData{}, false, nil
	}
	if err != nil {
		return webauthn.SessionData{}, false, err
	}
	var s webauthn.SessionData
	if err := json.Unmarshal(raw, &s); err != nil {
		return webauthn.SessionData{}, false, fmt.Errorf("identity: decode ceremony: %w", err)
	}
	return s, true, nil
}

// spend takes a ceremony out in a transaction of its own, committed before
// the answer is checked. Inside the checking transaction a failed answer
// would roll the delete back and leave the challenge to be tried again.
func (p *Passkeys) spend(ctx context.Context, id uuid.UUID, kind string, principalID *uuid.UUID) (webauthn.SessionData, bool, error) {
	var (
		s  webauthn.SessionData
		ok bool
	)
	err := db.WithoutPrincipal(ctx, p.pool, func(tx pgx.Tx) error {
		var err error
		s, ok, err = spendCeremony(ctx, tx, id, kind, principalID)
		return err
	})
	return s, ok, err
}

// BeginLogin issues a challenge any of this installation's passkeys can
// answer. No account is named: the device offers the passkeys it holds.
func (p *Passkeys) BeginLogin(ctx context.Context) (uuid.UUID, *protocol.CredentialAssertion, error) {
	assertion, s, err := p.wa.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("identity: begin passkey login: %w", err)
	}
	var id uuid.UUID
	err = db.WithoutPrincipal(ctx, p.pool, func(tx pgx.Tx) error {
		id, err = startCeremony(ctx, tx, "login", nil, p.MaxOpenLogins, s)
		return err
	})
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("identity: begin passkey login: %w", err)
	}
	return id, assertion, nil
}

// FinishLogin verifies the device's answer to ceremony and returns the
// principal it signs in and the passkey that did it, which the session is
// issued against (IssueSessionFromPasskey). Every failure is ErrPasskeyFailed; detail, for the
// log only, says which.
func (p *Passkeys) FinishLogin(ctx context.Context, ceremony uuid.UUID, response []byte) (principal Principal, credentialID []byte, detail string, err error) {
	// Spent before anything else, so even a malformed answer uses it up.
	s, ok, err := p.spend(ctx, ceremony, "login", nil)
	if err != nil {
		return Principal{}, nil, "", fmt.Errorf("identity: finish passkey login: %w", err)
	}
	if !ok {
		return Principal{}, nil, "no such ceremony, or it expired or was spent", ErrPasskeyFailed
	}
	parsed, perr := protocol.ParseCredentialRequestResponseBytes(response)
	if perr != nil {
		return Principal{}, nil, "malformed response: " + perr.Error(), ErrPasskeyFailed
	}
	store := NewStore()
	err = db.WithoutPrincipal(ctx, p.pool, func(tx pgx.Tx) error {
		var userID uuid.UUID
		handler := func(rawID, userHandle []byte) (webauthn.User, error) {
			id, err := uuid.FromBytes(userHandle)
			if err != nil {
				return nil, err
			}
			userID = id
			return loadPasskeyUser(ctx, tx, id)
		}
		_, cred, verr := p.wa.ValidatePasskeyLogin(handler, s, parsed)
		if verr != nil {
			detail = "did not verify: " + verr.Error()
			return ErrPasskeyFailed
		}
		// A counter that went backwards means a copy of the key exists
		// somewhere it should not. Refuse rather than warn.
		if cred.Authenticator.CloneWarning {
			detail = "sign counter went backwards: a cloned authenticator"
			return ErrPasskeyFailed
		}
		raw, err := json.Marshal(cred)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx,
			`UPDATE passkeys SET credential = $1, last_used_at = now() WHERE user_id = $2 AND credential_id = $3`,
			raw, userID, cred.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			detail = "credential is not this user's"
			return ErrPasskeyFailed
		}
		credentialID = cred.ID
		principal, err = store.PrincipalForUser(ctx, tx, userID)
		if errors.Is(err, ErrNotFound) {
			detail = "user has no principal"
			return ErrPasskeyFailed
		}
		return err
	})
	if errors.Is(err, ErrPasskeyFailed) {
		return Principal{}, nil, detail, ErrPasskeyFailed
	}
	if err != nil {
		return Principal{}, nil, "", fmt.Errorf("identity: finish passkey login: %w", err)
	}
	return principal, credentialID, "", nil
}

// requirePersonUser resolves the user behind principalID and checks the
// request is that person signed in themselves.
func requirePersonUser(ctx context.Context, tx pgx.Tx, principalID uuid.UUID, clientID *uuid.UUID) (uuid.UUID, error) {
	ok, err := IsPersonSignedIn(ctx, tx, principalID, clientID)
	if err != nil {
		return uuid.Nil, err
	}
	if !ok {
		return uuid.Nil, ErrPasskeyNeedsPerson
	}
	p, err := NewStore().GetPrincipal(ctx, tx, principalID)
	if err != nil {
		return uuid.Nil, err
	}
	if p.UserID == nil {
		return uuid.Nil, ErrPasskeyNeedsPerson
	}
	return *p.UserID, nil
}

// BeginRegistration issues a challenge for the person's device to create a
// passkey. Passkeys they already have are excluded, so a device that holds
// one says so instead of making a second.
func (p *Passkeys) BeginRegistration(ctx context.Context, principalID uuid.UUID, clientID *uuid.UUID) (uuid.UUID, *protocol.CredentialCreation, error) {
	var (
		id       uuid.UUID
		creation *protocol.CredentialCreation
	)
	err := db.WithoutPrincipal(ctx, p.pool, func(tx pgx.Tx) error {
		userID, err := requirePersonUser(ctx, tx, principalID, clientID)
		if err != nil {
			return err
		}
		user, err := loadPasskeyUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		if len(user.credentials) >= maxPasskeysPerUser {
			return fmt.Errorf("%w: at most %d passkeys per account", ErrPasskeyRegistration, maxPasskeysPerUser)
		}
		var s *webauthn.SessionData
		creation, s, err = p.wa.BeginRegistration(user,
			webauthn.WithExclusions(webauthn.Credentials(user.credentials).CredentialDescriptors()),
		)
		if err != nil {
			return err
		}
		id, err = startCeremony(ctx, tx, "register", &principalID, maxOpenRegistrations, s)
		return err
	})
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("identity: begin passkey registration: %w", err)
	}
	return id, creation, nil
}

// FinishRegistration verifies the device's new passkey and stores it under
// name. The ceremony must be this principal's own.
func (p *Passkeys) FinishRegistration(ctx context.Context, principalID uuid.UUID, clientID *uuid.UUID, ceremony uuid.UUID, name string, response []byte) (Passkey, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 64 {
		return Passkey{}, ErrPasskeyName
	}
	// Spent first and on its own, for the reason FinishLogin gives. Only
	// the principal that began it can, so nobody else can burn it.
	s, ok, err := p.spend(ctx, ceremony, "register", &principalID)
	if err != nil {
		return Passkey{}, fmt.Errorf("identity: finish passkey registration: %w", err)
	}
	parsed, perr := protocol.ParseCredentialCreationResponseBytes(response)
	var out Passkey
	err = db.WithoutPrincipal(ctx, p.pool, func(tx pgx.Tx) error {
		userID, err := requirePersonUser(ctx, tx, principalID, clientID)
		if err != nil {
			return err
		}
		if !ok || perr != nil {
			return ErrPasskeyRegistration
		}
		// Under the credential lock, like issuing a token: a reset that
		// removes every passkey either already happened, and the session
		// asking is revoked, or waits and removes this one too.
		if err := requireActiveIssuer(ctx, tx, principalID, clientID); err != nil {
			return err
		}
		// Counted again here, under the lock: several registrations begun
		// at nineteen would otherwise all finish.
		var have int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM passkeys WHERE user_id = $1`, userID).Scan(&have); err != nil {
			return err
		}
		if have >= maxPasskeysPerUser {
			return fmt.Errorf("%w: at most %d passkeys per account", ErrPasskeyRegistration, maxPasskeysPerUser)
		}
		user, err := loadPasskeyUser(ctx, tx, userID)
		if err != nil {
			return err
		}
		cred, err := p.wa.CreateCredential(user, s, parsed)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrPasskeyRegistration, err)
		}
		// What the table accepts, checked here so a strange authenticator
		// gets a refusal rather than a constraint error.
		if len(cred.ID) < 16 || len(cred.ID) > 1023 {
			return fmt.Errorf("%w: credential id of %d bytes", ErrPasskeyRegistration, len(cred.ID))
		}
		raw, err := json.Marshal(cred)
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx,
			`INSERT INTO passkeys (user_id, credential_id, credential, name) VALUES ($1, $2, $3, $4)
			 ON CONFLICT (credential_id) DO NOTHING
			 RETURNING id, name, created_at, last_used_at`,
			userID, cred.ID, raw, name,
		).Scan(&out.ID, &out.Name, &out.CreatedAt, &out.LastUsedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPasskeyExists
		}
		out.Synced = cred.Flags.BackupState
		return err
	})
	if err != nil {
		return Passkey{}, fmt.Errorf("identity: finish passkey registration: %w", err)
	}
	return out, nil
}

// ListPasskeys returns the passkeys of the user behind principalID. Seeing
// your own list needs no more than being signed in.
func ListPasskeys(ctx context.Context, pool *db.Pool, principalID uuid.UUID) ([]Passkey, error) {
	var out []Passkey
	err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT k.id, k.name, k.created_at, k.last_used_at, coalesce((k.credential->'flags'->>'backupState')::boolean, false)
			 FROM passkeys k JOIN principals p ON p.user_id = k.user_id
			 WHERE p.id = $1 ORDER BY k.created_at`, principalID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var k Passkey
			if err := rows.Scan(&k.ID, &k.Name, &k.CreatedAt, &k.LastUsedAt, &k.Synced); err != nil {
				return err
			}
			out = append(out, k)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, fmt.Errorf("identity: list passkeys: %w", err)
	}
	return out, nil
}

// DeletePasskey removes one of the person's own passkeys. Someone else's id
// is indistinguishable from one that does not exist.
func DeletePasskey(ctx context.Context, pool *db.Pool, principalID uuid.UUID, clientID *uuid.UUID, id uuid.UUID) error {
	err := db.WithoutPrincipal(ctx, pool, func(tx pgx.Tx) error {
		userID, err := requirePersonUser(ctx, tx, principalID, clientID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM passkeys WHERE id = $1 AND user_id = $2`, id, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("identity: delete passkey: %w", err)
	}
	return nil
}
