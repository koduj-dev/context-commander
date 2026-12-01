-- How a browser session was signed in (docs/adr/0046).
--
-- Every "only a person in the interface" check trusted any session. But
-- POST /v1/auth/token turns a person's own access token into a session, so
-- an agent holding that token could pass for the person. A session now
-- records how it began, and only a sign-in that proves the person (a
-- password, a passkey, the directory, single sign-on, first-run setup)
-- passes those checks. A session from a token still works for everything
-- else.
--
-- Sessions that exist when this runs have no method and so do not pass.
-- They expire within twelve hours; signing in again is all it takes.

ALTER TABLE client_credentials ADD COLUMN signed_in_with text
  CHECK (signed_in_with IN ('password', 'passkey', 'ldap', 'oidc', 'setup', 'token'));
ALTER TABLE client_credentials ADD CONSTRAINT client_credentials_signed_in_with_session
  CHECK (signed_in_with IS NULL OR client_type = 'session');
