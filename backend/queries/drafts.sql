-- name: SelectDraftChunks :many
SELECT id, article_id, content, title, canonical_url, published_at, publisher FROM (
  SELECT c.id, c.article_id, c.content, a.title, a.canonical_url, a.published_at, src.name AS publisher,
         c.embedding <=> s.centroid AS dist,
         row_number() OVER (PARTITION BY a.source_id ORDER BY c.embedding <=> s.centroid, c.id) AS rn
  FROM stories s
  JOIN articles a ON a.story_id = s.id AND a.status = 'ready'
  JOIN chunks c ON c.article_id = a.id
  JOIN sources src ON src.id = a.source_id
  WHERE s.id = sqlc.arg('story_id')
) t WHERE rn <= sqlc.arg('per_source')::int ORDER BY dist, id LIMIT sqlc.arg('max_rows');

-- name: LockDraftVersions :exec
SELECT pg_advisory_xact_lock(728002, sqlc.arg('story_id')::bigint::int);

-- name: InsertDraft :one
INSERT INTO drafts (story_id, created_by, language, version, body, prompt_version)
SELECT sqlc.arg('story_id'), sqlc.arg('created_by'), sqlc.arg('language'),
       COALESCE((SELECT max(d.version) FROM drafts d WHERE d.story_id = sqlc.arg('story_id') AND d.language = sqlc.arg('language')), 0) + 1,
       sqlc.arg('body'), sqlc.arg('prompt_version')
RETURNING *;

-- name: ListDrafts :many
SELECT * FROM drafts WHERE story_id = $1 AND (created_by = sqlc.arg('user_id') OR sqlc.arg('is_admin')::bool)
ORDER BY id DESC LIMIT 100;

-- name: GetDraft :one
SELECT * FROM drafts WHERE id = $1 AND (created_by = sqlc.arg('user_id') OR sqlc.arg('is_admin')::bool);

-- name: SetFactCheck :one
UPDATE drafts SET fact_check = $2 WHERE id = $1 RETURNING *;
