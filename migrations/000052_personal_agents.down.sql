DROP INDEX IF EXISTS client_credentials_active_agent_name_idx;
ALTER TABLE client_credentials DROP COLUMN IF EXISTS agent_name;
