// Package passkeytest is a software passkey for tests: it answers the
// options the server sends the browser the way a real device would, with a
// P-256 key, "none" attestation and a real signature, so a test exercises
// the server's whole verification and not a stub of it.
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"

	"github.com/fxamacker/cbor/v2"
)

// Authenticator flags (WebAuthn §6.1).
const (
	flagUserPresent      = 0x01
	flagUserVerified     = 0x04
	flagAttestedCredData = 0x40
)

// Authenticator holds one passkey.
type Authenticator struct {
	// Origin is where the "browser" says the page came from. Tests change it
	// to play a phishing page.
	Origin string
	// RPID overrides the relying party the signature is bound to; empty
	// takes the one the server asked for.
	RPID string
	// SkipUserVerification answers as a device that was only touched, not
	// unlocked with a fingerprint or PIN.
	SkipUserVerification bool
	// Counter is the signature counter the next answer carries. Real
	// passkeys often keep it at 0; a test sets it to play a cloned key.
	Counter uint32
	// UserHandle overrides the account the answer claims to be for; empty
	// sends the one the passkey was created for.
	UserHandle []byte

	key          *ecdsa.PrivateKey
	credentialID []byte
	userHandle   []byte
}

// New makes an authenticator for pages at origin.
func New(origin string) *Authenticator {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	id := make([]byte, 32)
	if _, err := rand.Read(id); err != nil {
		panic(err)
	}
	return &Authenticator{Origin: origin, key: key, credentialID: id}
}

// CredentialID is the passkey's id, as the server stores it.
func (a *Authenticator) CredentialID() []byte { return a.credentialID }

var b64 = base64.RawURLEncoding

// options is the part of the server's creation or request options the
// device reads.
type options struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	} `json:"publicKey"`
}

func (a *Authenticator) parse(raw []byte) (options, string, error) {
	var o options
	if err := json.Unmarshal(raw, &o); err != nil {
		return o, "", fmt.Errorf("passkeytest: options: %w", err)
	}
	if o.PublicKey.Challenge == "" {
		return o, "", fmt.Errorf("passkeytest: options carry no challenge")
	}
	rp := a.RPID
	if rp == "" {
		rp = o.PublicKey.RP.ID
	}
	if rp == "" {
		rp = o.PublicKey.RPID
	}
	return o, rp, nil
}

func (a *Authenticator) clientData(kind, challenge string) []byte {
	cd, _ := json.Marshal(map[string]any{
		"type": kind, "challenge": challenge, "origin": a.Origin, "crossOrigin": false,
	})
	return cd
}

func (a *Authenticator) authData(rpID string, extra []byte, attested bool) []byte {
	h := sha256.Sum256([]byte(rpID))
	flags := byte(flagUserPresent)
	if !a.SkipUserVerification {
		flags |= flagUserVerified
	}
	if attested {
		flags |= flagAttestedCredData
	}
	out := append([]byte{}, h[:]...)
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, a.Counter)
	return append(out, extra...)
}

// Create answers creation options (what POST …/passkeys/begin returns as
// "options") with a new passkey, as the JSON a browser would send back.
func (a *Authenticator) Create(rawOptions []byte) ([]byte, error) {
	o, rpID, err := a.parse(rawOptions)
	if err != nil {
		return nil, err
	}
	if a.userHandle, err = b64.DecodeString(o.PublicKey.User.ID); err != nil {
		return nil, fmt.Errorf("passkeytest: user id: %w", err)
	}
	cose, err := cbor.Marshal(map[int]any{
		1: 2, 3: -7, -1: 1,
		-2: a.key.X.FillBytes(make([]byte, 32)),
		-3: a.key.Y.FillBytes(make([]byte, 32)),
	})
	if err != nil {
		return nil, err
	}
	attested := make([]byte, 16)                                                    // AAGUID: none
	attested = binary.BigEndian.AppendUint16(attested, uint16(len(a.credentialID))) //nolint:gosec // G115: always 32 bytes
	attested = append(attested, a.credentialID...)
	attested = append(attested, cose...)

	attObj, err := cbor.Marshal(map[string]any{
		"fmt": "none", "attStmt": map[string]any{}, "authData": a.authData(rpID, attested, true),
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credentialID), "rawId": b64.EncodeToString(a.credentialID),
		"type": "public-key", "authenticatorAttachment": "platform",
		"clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(a.clientData("webauthn.create", o.PublicKey.Challenge)),
			"attestationObject": b64.EncodeToString(attObj),
			"transports":        []string{"internal"},
		},
	})
}

func (a *Authenticator) handle() []byte {
	if a.UserHandle != nil {
		return a.UserHandle
	}
	return a.userHandle
}

// Get answers request options (what POST /v1/auth/passkey/begin returns as
// "options") by signing the challenge.
func (a *Authenticator) Get(rawOptions []byte) ([]byte, error) {
	o, rpID, err := a.parse(rawOptions)
	if err != nil {
		return nil, err
	}
	authData := a.authData(rpID, nil, false)
	cd := a.clientData("webauthn.get", o.PublicKey.Challenge)
	cdHash := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, authData...), cdHash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"id": b64.EncodeToString(a.credentialID), "rawId": b64.EncodeToString(a.credentialID),
		"type": "public-key", "authenticatorAttachment": "platform",
		"clientExtensionResults": map[string]any{},
		"response": map[string]any{
			"clientDataJSON":    b64.EncodeToString(cd),
			"authenticatorData": b64.EncodeToString(authData),
			"signature":         b64.EncodeToString(sig),
			"userHandle":        b64.EncodeToString(a.handle()),
		},
	})
}
