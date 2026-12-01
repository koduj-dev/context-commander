# 0047. Passkeys

## Status

Accepted, 2026-12-01. Builds on [ADR 0046](0046-only-a-sign-in-is-a-person.md),
which reserved the `passkey` sign-in method.

## Context

Since ADR 0046, only a sign-in that proves the person may approve, accept
or delete. A session from an access token may not. That leaves people who
reach the interface through a token, and people who would rather not type a
password, with a password as the only way in on installations without
single sign-on. The maintainer asked for passkeys in the browser.

A passkey is a key pair a person's device creates for one site. The device
keeps the private key and unlocks it with a fingerprint, face or PIN. The
site keeps the public key. The browser binds each passkey to the site's
host, so a look-alike page cannot ask for it. There is no password to
phish, reuse or leak.

## Decision

**Passkeys sign a person in, and that session proves the person.** A
session started by a passkey is recorded as `passkey` and passes every
check that needs a person.

**Registering or removing one takes the person signed in themselves.** A
passkey is a way in. A session from a token could otherwise add one and
sign in with it as the person. Adding happens under *Preferences*, with a
name the person chooses. They may have up to twenty.

**The device must verify the person** (WebAuthn user verification
`required`), not only detect a touch. A stolen security key alone is not
enough. Passkeys are discoverable, so signing in needs no email typed
first. No attestation is asked for: which device made the key is not this
server's business, and asking makes some devices prompt for consent.

**Each challenge is answered once.** A ceremony (one challenge) is stored
in `passkey_ceremonies` and deleted, in a transaction of its own, before
the answer is checked. A replayed answer, or a second answer racing the
first, finds nothing, and so does a failed one. A registration ceremony
belongs to the principal that began it, and nobody else can spend it.
Ceremonies last five minutes.

**Open challenges are capped.** Beginning a sign-in needs no credential and
writes a row. Behind a local proxy without `--trusted-proxies` there is no
per-address limit, so at most 10,000 sign-in challenges may be open across
the installation, and five registrations per person. Past that, begin
answers 503 with `Retry-After`. The twenty-passkey limit is counted again
when a registration finishes, under the credential lock, so registrations
begun in parallel cannot exceed it.

**A key whose signature counter goes backwards is refused.** It means a
copy exists somewhere. Synced passkeys keep the counter at zero and are
unaffected.

**Stored:** the public key and what go-webauthn records about the
credential (counter, flags, transports), the credential id, a name, and
when it was added and last used. Migration 000056. Like `user_passwords`,
the table has no row-level security, because it is read before anyone is
signed in, and only `internal/identity` touches it.

**Bound to an address the operator states.** `CC_PUBLIC_URL` (or
`--public-url`) names it, and its host is the relying party id. Unset, the
server offers no passkeys and their endpoints answer 404. A browser allows
passkeys only over https, or over plain http on `localhost`.

**An administrator's reset that revokes everything removes passkeys too**
(ADR 0046). A passkey someone else added to a compromised account would
otherwise outlive every revoked token. The reset and a passkey being
registered at that moment take the same lock as issuing a token, so the
new passkey is either refused or removed with the rest. The session a
passkey sign-in starts is issued under that lock too, and only if the
passkey still exists.

**A temporary password still has to be changed.** A session from a passkey
is held to an administrator's temporary password (ADR 0041) like any
other session.

The library is `github.com/go-webauthn/webauthn`, which implements the
verification. The server keeps the policy: who may register, single use,
the counter, the session it starts.

## Consequences

- People can sign in without a password, and approve things with that
  session.
- Changing the installation's address leaves passkeys made for the old
  one unusable. People add new ones, and the old ones can be removed.
- Tests use a software authenticator (`internal/identity/passkeytest`) that
  creates real keys and signatures. Wrong origin, wrong relying party,
  missing user verification, replay, expiry and a cloned counter are tested
  against the real verification, not a stub.
