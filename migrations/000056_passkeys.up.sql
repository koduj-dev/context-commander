-- Passkeys (docs/adr/0047).
--
-- A passkey signs a person in without a password: the browser asks their
-- device, the device checks a fingerprint, face or PIN, and signs a
-- challenge with a key that never leaves it. Only the public key is stored
-- here. A session it starts proves the person (docs/adr/0046).
--
-- Like user_passwords, no RLS: these rows are read before anyone is signed
-- in, and only internal/identity touches them.

CREATE TABLE passkeys (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  -- The authenticator's credential id, which the browser presents at
  -- sign-in. Unique across the installation.
  credential_id bytea NOT NULL UNIQUE CHECK (length(credential_id) BETWEEN 16 AND 1023),
  -- The verified credential as go-webauthn records it: public key, sign
  -- counter, flags, transports, AAGUID.
  credential    jsonb NOT NULL,
  name          text NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
  created_at    timestamptz NOT NULL DEFAULT now(),
  last_used_at  timestamptz
);
CREATE INDEX passkeys_user_idx ON passkeys (user_id);

-- A ceremony is one challenge, issued to begin a sign-in or a registration
-- and spent by finishing it. Stored here rather than in a cookie so that it
-- can be spent exactly once: a replayed answer finds nothing to match.
CREATE TABLE passkey_ceremonies (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  kind         text NOT NULL CHECK (kind IN ('login', 'register')),
  -- Set for a registration: only this principal may finish it.
  principal_id uuid REFERENCES principals(id) ON DELETE CASCADE,
  session      jsonb NOT NULL,
  expires_at   timestamptz NOT NULL,
  CHECK ((kind = 'register') = (principal_id IS NOT NULL))
);
CREATE INDEX passkey_ceremonies_expires_idx ON passkey_ceremonies (expires_at);
-- Beginning a ceremony counts the open ones of its kind (and principal) to
-- cap them; this keeps that count an index scan.
CREATE INDEX passkey_ceremonies_kind_idx ON passkey_ceremonies (kind, principal_id);

GRANT SELECT, INSERT, UPDATE, DELETE ON passkeys TO cc_app;
GRANT SELECT, INSERT, DELETE ON passkey_ceremonies TO cc_app;
