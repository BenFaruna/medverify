-- +goose Up
-- A pack is a conversation. Archiving is a soft delete: the scan disappears
-- from the active conversation list but stays readable (and erasable) until the
-- retention sweep removes it. The sweep uses archived_at as its cutoff, so an
-- archived pack is deleted after the configured archive window, not from the
-- moment it was created.
ALTER TABLE scans ADD COLUMN archived_at timestamptz;

-- The side panel reads active conversations by tenant, newest activity first.
-- A partial index keeps archived rows out of that hot path.
CREATE INDEX scans_client_active_idx
  ON scans (client_key, created_at DESC)
  WHERE archived_at IS NULL;

CREATE INDEX scans_archived_idx
  ON scans (archived_at)
  WHERE archived_at IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS scans_archived_idx;
DROP INDEX IF EXISTS scans_client_active_idx;
ALTER TABLE scans DROP COLUMN IF EXISTS archived_at;
