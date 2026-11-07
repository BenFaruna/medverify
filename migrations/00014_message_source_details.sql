-- +goose Up
-- The transcript keeps the source ids for audit. The display details (label,
-- kind, title, URL) are stored alongside them so reopening a conversation can
-- rebuild the citation list with real titles and links instead of raw chunk
-- ids. The passage text is deliberately not duplicated here: it already lives
-- in the RAG store and in the assistant's answer.
ALTER TABLE messages
  ADD COLUMN source_details jsonb NOT NULL DEFAULT '[]'::jsonb;

-- +goose Down
ALTER TABLE messages DROP COLUMN IF EXISTS source_details;
