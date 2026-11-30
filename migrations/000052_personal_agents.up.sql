-- Personal agents (docs/adr/0044).
--
-- A personal agent is a named token of a person: it acts as that person,
-- everywhere they have access and nowhere else, and what it does is shown
-- as "person · agent". The name lives on the credential, so revoking the
-- token ends the agent, and removing the person's access removes its
-- access too. Names are unique among a person's active agents.

ALTER TABLE client_credentials ADD COLUMN agent_name text
  CHECK (agent_name IS NULL OR length(agent_name) BETWEEN 1 AND 64);
CREATE UNIQUE INDEX client_credentials_active_agent_name_idx
  ON client_credentials (principal_id, lower(agent_name))
  WHERE agent_name IS NOT NULL AND revoked_at IS NULL;
