-- Queries for the grounded assistant (phase 09). All reads are scoped by the
-- conversation's scan; there is no query that accepts a product or NRN from a
-- caller in place of a scan.

-- name: GetConversationByScan :one
SELECT * FROM conversations WHERE scan_id = @scan_id;

-- name: CreateConversation :one
INSERT INTO conversations (
  id, scan_id, language, rules_version, prompt_version, expires_at
) VALUES (
  @id, @scan_id, @language, @rules_version, @prompt_version, @expires_at
)
ON CONFLICT (scan_id) DO NOTHING
RETURNING *;

-- name: TouchConversation :exec
UPDATE conversations SET last_turn_at = now() WHERE id = @id;

-- name: CountConversationUserMessages :one
SELECT count(*)::bigint AS count
FROM messages
WHERE conversation_id = @conversation_id AND role = 'user';

-- name: InsertMessage :one
INSERT INTO messages (
  conversation_id, scan_id, turn, role, content, intent, language,
  tool_names, source_ids, source_details, verifier, refusal_reason
) VALUES (
  @conversation_id, @scan_id, @turn, @role, @content, sqlc.narg('intent'),
  sqlc.narg('language'), @tool_names, @source_ids, @source_details,
  sqlc.narg('verifier'), sqlc.narg('refusal_reason')
)
RETURNING *;

-- name: ListMessages :many
SELECT * FROM messages
WHERE conversation_id = @conversation_id
ORDER BY turn, id;

-- name: InsertAssistantToolCall :exec
INSERT INTO assistant_tool_calls (
  conversation_id, scan_id, turn, tool_name, arguments, outcome, source_ids,
  latency_ms
) VALUES (
  @conversation_id, @scan_id, @turn, @tool_name, @arguments, @outcome,
  @source_ids, @latency_ms
);

-- name: DeleteExpiredConversations :execrows
DELETE FROM conversations WHERE expires_at < now();

-- name: ListConversations :many
-- A conversation is a pack: one scan has at most one assistant transcript.
-- The list is scan-centric so a pack still appears after its transcript TTL
-- has passed. Title and preview come from stored data only; nothing here calls
-- a model.
SELECT
  s.id AS scan_id,
  s.status,
  COALESCE(s.language, 'en') AS language,
  s.archived_at,
  s.created_at,
  COALESCE(s.completed_at, s.updated_at) AS updated_at,
  r.extracted,
  COALESCE(r.verdict_code, '') AS verdict_code,
  COALESCE(last_message.content, '') AS preview,
  COALESCE(last_message.created_at, s.created_at) AS last_turn_at
FROM scans s
LEFT JOIN scan_results r ON r.scan_id = s.id
LEFT JOIN LATERAL (
  SELECT m.content, m.created_at
  FROM messages m
  WHERE m.scan_id = s.id
  ORDER BY m.created_at DESC, m.id DESC
  LIMIT 1
) AS last_message ON true
WHERE s.client_key = @client_key
  AND CASE
    WHEN @archived_only::boolean THEN s.archived_at IS NOT NULL
    ELSE s.archived_at IS NULL
  END
ORDER BY COALESCE(last_message.created_at, s.completed_at, s.created_at) DESC
LIMIT @row_limit::integer;

-- name: GetConversationSummary :one
SELECT
  s.id AS scan_id,
  s.status,
  COALESCE(s.language, 'en') AS language,
  s.archived_at,
  s.created_at,
  COALESCE(s.completed_at, s.updated_at) AS updated_at,
  r.extracted,
  COALESCE(r.verdict_code, '') AS verdict_code,
  COALESCE(last_message.content, '') AS preview,
  COALESCE(last_message.created_at, s.created_at) AS last_turn_at
FROM scans s
LEFT JOIN scan_results r ON r.scan_id = s.id
LEFT JOIN LATERAL (
  SELECT m.content, m.created_at
  FROM messages m
  WHERE m.scan_id = s.id
  ORDER BY m.created_at DESC, m.id DESC
  LIMIT 1
) AS last_message ON true
WHERE s.client_key = @client_key AND s.id = @scan_id;
