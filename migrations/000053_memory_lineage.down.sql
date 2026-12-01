GRANT DELETE ON memories TO cc_app;
DROP TABLE IF EXISTS memory_supersessions;
-- Deleted row by row first, so the quota trigger gives the bytes back.
DELETE FROM memory_versions;
DROP TABLE IF EXISTS memory_versions;
ALTER TABLE memories DROP COLUMN IF EXISTS version_written_at, DROP COLUMN IF EXISTS updated_by_client, DROP COLUMN IF EXISTS updated_by_principal;
