-- Client types the server assigns itself (security fix, 2026-12-01).
--
-- POST /v1/me/tokens and the administrators' token endpoint accepted any
-- client_type, "session" included. Every "only a person signed in to the
-- interface" check trusts the session type, so a token holder — an agent —
-- could mint itself a credential that passed for the person. The endpoints
-- now refuse "session" and "agent"; this revokes what they may have minted.
--
-- A real session is made by sign-in with a fixed 12-hour lifetime
-- (identity.SessionLifetime), so a session-type row without an expiry, or
-- one that outlives a sign-in, did not come from sign-in. A personal agent
-- always has its name; an "agent" row without one came through /me/tokens.
UPDATE client_credentials SET revoked_at = now()
WHERE revoked_at IS NULL AND lower(client_type) = 'session'
  AND (expires_at IS NULL OR expires_at > created_at + interval '13 hours');

UPDATE client_credentials SET revoked_at = now()
WHERE revoked_at IS NULL AND lower(client_type) = 'agent' AND agent_name IS NULL;

-- Case variants ("Session", "AGENT") were never a type the server makes and
-- would only confuse a reader; revoke them too.
UPDATE client_credentials SET revoked_at = now()
WHERE revoked_at IS NULL AND lower(client_type) IN ('session', 'agent')
  AND client_type NOT IN ('session', 'agent');
