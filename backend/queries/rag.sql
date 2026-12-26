-- name: HybridSearch :many
WITH vec AS (
  SELECT id, row_number() OVER (ORDER BY dist) AS rnk
  FROM (
    SELECT c.id, c.embedding <=> sqlc.arg('vec')::vector AS dist
    FROM chunks c JOIN articles a ON a.id = c.article_id
    WHERE sqlc.arg('use_vector')::bool AND a.status = 'ready'
      AND a.published_at >= sqlc.arg('from_date')::timestamptz AND a.published_at < sqlc.arg('to_date')::timestamptz
      AND (sqlc.arg('language')::text = '' OR a.language = sqlc.arg('language')::text)
      AND (cardinality(sqlc.arg('source_ids')::bigint[]) = 0 OR a.source_id = ANY(sqlc.arg('source_ids')::bigint[]))
    ORDER BY c.embedding <=> sqlc.arg('vec')::vector
    LIMIT 40
  ) v
),
txt AS (
  SELECT id, row_number() OVER (ORDER BY score DESC) AS rnk
  FROM (
    SELECT c.id, ts_rank_cd(c.tsv, q) AS score
    FROM chunks c
    JOIN articles a ON a.id = c.article_id
    CROSS JOIN websearch_to_tsquery('simple', sqlc.arg('keywords')::text) q
    WHERE c.tsv @@ q AND a.status = 'ready'
      AND a.published_at >= sqlc.arg('from_date')::timestamptz AND a.published_at < sqlc.arg('to_date')::timestamptz
      AND (sqlc.arg('language')::text = '' OR a.language = sqlc.arg('language')::text)
      AND (cardinality(sqlc.arg('source_ids')::bigint[]) = 0 OR a.source_id = ANY(sqlc.arg('source_ids')::bigint[]))
    ORDER BY score DESC
    LIMIT 40
  ) t
),
fused AS (
  SELECT id, sum(1.0 / (60 + rnk)) AS score
  FROM (SELECT id, rnk FROM vec UNION ALL SELECT id, rnk FROM txt) r
  GROUP BY id
)
SELECT c.id, c.article_id, c.content, a.title, a.canonical_url, a.published_at, a.language,
       a.source_id, s.name AS publisher, f.score::float8 AS score,
       (CASE WHEN sqlc.arg('use_vector')::bool THEN 1 - (c.embedding <=> sqlc.arg('vec')::vector) ELSE 0 END)::float8 AS similarity
FROM fused f
JOIN chunks c ON c.id = f.id
JOIN articles a ON a.id = c.article_id
JOIN sources s ON s.id = a.source_id
ORDER BY f.score DESC, c.id
LIMIT sqlc.arg('max_rows');

-- name: CreateConversation :one
INSERT INTO conversations (user_id, title) VALUES ($1, $2) RETURNING id;

-- name: ListConversations :many
SELECT id, title, created_at FROM conversations WHERE user_id = $1 ORDER BY id DESC LIMIT 100;

-- name: GetConversation :one
SELECT * FROM conversations WHERE id = $1 AND user_id = $2;

-- name: InsertMessage :one
INSERT INTO messages (conversation_id, role, content, citations) VALUES ($1, $2, $3, $4) RETURNING id;

-- name: ListMessages :many
SELECT id, role, content, citations, created_at FROM messages WHERE conversation_id = $1 ORDER BY id LIMIT 500;

-- name: RecentMessages :many
SELECT role, content FROM messages WHERE conversation_id = $1 ORDER BY id DESC LIMIT 6;
