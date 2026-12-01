-- Memories never disappear (docs/adr/0045): every edit keeps the version it
-- replaces, a replacement is a record with a reason, and cc_app can no
-- longer delete a memory at all.

-- Who wrote the current version, so a kept version can name its author.
-- version_written_at is when the current text was written; updated_at also
-- moves on a status change, which writes no text.
ALTER TABLE memories
  ADD COLUMN updated_by_principal uuid REFERENCES principals (id),
  ADD COLUMN updated_by_client    uuid REFERENCES client_credentials (id) ON DELETE SET NULL,
  ADD COLUMN version_written_at   timestamptz;

-- One row per earlier version, copied as stored: the ciphertext is still
-- sealed under that version's encryption context, so nothing is re-encrypted.
CREATE TABLE memory_versions (
  project_id           uuid NOT NULL REFERENCES projects (id),
  memory_id            uuid NOT NULL REFERENCES memories (id) ON DELETE CASCADE,
  version              int  NOT NULL,
  kind                 text NOT NULL,
  branch               text,
  ticket_key           text,
  ticket_url           text,
  tags                 text[] NOT NULL DEFAULT '{}',
  assignee_principal   uuid REFERENCES principals (id),
  ciphertext           bytea NOT NULL,
  nonce                bytea NOT NULL,
  wrapped_dek          bytea NOT NULL,
  project_key_version  int NOT NULL,
  written_by_principal uuid REFERENCES principals (id),
  written_by_client    uuid REFERENCES client_credentials (id) ON DELETE SET NULL,
  written_at           timestamptz NOT NULL,
  PRIMARY KEY (memory_id, version),
  FOREIGN KEY (project_id, project_key_version) REFERENCES project_keys (project_id, key_version)
);

ALTER TABLE memory_versions ENABLE ROW LEVEL SECURITY;
CREATE POLICY project_scoped ON memory_versions
  USING (cc_has_project_access(current_setting('app.current_principal_id', true), project_id));
-- Immutable: a version is what was there.
GRANT SELECT, INSERT ON memory_versions TO cc_app;

-- Kept versions count against the namespace quota like the memory itself.
CREATE TRIGGER memory_versions_storage
  AFTER INSERT OR DELETE ON memory_versions
  FOR EACH ROW EXECUTE FUNCTION cc_plan_text_storage();

-- "old is replaced by new, because …". Many to many. The reason is content,
-- so it is encrypted; it is NULL only on rows carried over from the single
-- superseded_by pointer below, which never recorded one.
CREATE TABLE memory_supersessions (
  id                   uuid PRIMARY KEY,
  project_id           uuid NOT NULL REFERENCES projects (id),
  old_memory           uuid NOT NULL REFERENCES memories (id),
  new_memory           uuid NOT NULL REFERENCES memories (id),
  status               text NOT NULL CHECK (status IN ('proposed', 'accepted', 'rejected')),
  ciphertext           bytea,
  nonce                bytea,
  wrapped_dek          bytea,
  project_key_version  int,
  created_by_principal uuid REFERENCES principals (id),
  created_by_client    uuid REFERENCES client_credentials (id) ON DELETE SET NULL,
  created_at           timestamptz NOT NULL DEFAULT now(),
  decided_by_principal uuid REFERENCES principals (id),
  decided_at           timestamptz,
  -- A rejection's note, encrypted under the same envelope rules.
  note_ciphertext      bytea,
  note_nonce           bytea,
  note_wrapped_dek     bytea,
  note_key_version     int,
  CHECK (old_memory <> new_memory),
  CHECK ((ciphertext IS NULL) = (project_key_version IS NULL)),
  CHECK ((status = 'proposed') = (decided_at IS NULL)),
  FOREIGN KEY (project_id, project_key_version) REFERENCES project_keys (project_id, key_version),
  FOREIGN KEY (project_id, note_key_version) REFERENCES project_keys (project_id, key_version)
);

-- The same pair cannot be pending or in force twice; a rejected one may be
-- proposed again.
CREATE UNIQUE INDEX memory_supersessions_pair_idx
  ON memory_supersessions (old_memory, new_memory) WHERE status <> 'rejected';
CREATE INDEX memory_supersessions_old_idx ON memory_supersessions (old_memory);
CREATE INDEX memory_supersessions_new_idx ON memory_supersessions (new_memory);
CREATE INDEX memory_supersessions_project_idx ON memory_supersessions (project_id, status);

ALTER TABLE memory_supersessions ENABLE ROW LEVEL SECURITY;
CREATE POLICY project_scoped ON memory_supersessions
  USING (cc_has_project_access(current_setting('app.current_principal_id', true), project_id));
-- UPDATE only to decide a proposal; never DELETE.
GRANT SELECT, INSERT, UPDATE ON memory_supersessions TO cc_app;

-- Carry every existing replacement over, without a reason (none was kept).
INSERT INTO memory_supersessions (id, project_id, old_memory, new_memory, status, created_at, decided_at)
SELECT gen_random_uuid(), m.project_id, m.id, m.superseded_by, 'accepted', m.updated_at, m.updated_at
FROM memories m
WHERE m.superseded_by IS NOT NULL AND m.superseded_by <> m.id;

-- No one deletes a memory any more; the operator's purges run as cc_owner.
REVOKE DELETE ON memories FROM cc_app;
