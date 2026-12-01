ALTER TABLE client_credentials DROP CONSTRAINT IF EXISTS client_credentials_signed_in_with_session;
ALTER TABLE client_credentials DROP COLUMN IF EXISTS signed_in_with;
