-- name: ListSources :many
SELECT * FROM sources ORDER BY name, id;

-- name: CreateSource :one
INSERT INTO sources (name, feed_url, language, poll_seconds) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: EnsureSource :one
INSERT INTO sources (name, feed_url, language, is_active) VALUES ($1, $2, $3, $4)
ON CONFLICT (feed_url) DO UPDATE SET name = EXCLUDED.name
RETURNING *;

-- name: UpdateSource :one
UPDATE sources SET
  name = COALESCE(sqlc.narg('name'), name),
  feed_url = COALESCE(sqlc.narg('feed_url'), feed_url),
  language = COALESCE(sqlc.narg('language'), language),
  poll_seconds = COALESCE(sqlc.narg('poll_seconds'), poll_seconds),
  is_active = COALESCE(sqlc.narg('is_active'), is_active),
  -- A new URL invalidates the cached validators; any admin edit clears the failure backoff.
  etag = CASE WHEN COALESCE(sqlc.narg('feed_url'), feed_url) = feed_url THEN etag END,
  last_modified = CASE WHEN COALESCE(sqlc.narg('feed_url'), feed_url) = feed_url THEN last_modified END,
  failure_count = 0,
  next_fetch_at = now()
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: ClaimDueSources :many
UPDATE sources SET next_fetch_at = now() + make_interval(secs => poll_seconds)
WHERE id IN (
  SELECT s.id FROM sources s WHERE s.is_active AND s.next_fetch_at <= now()
  ORDER BY s.next_fetch_at LIMIT $1 FOR UPDATE SKIP LOCKED
)
RETURNING *;

-- name: MarkSourceFetched :exec
UPDATE sources SET failure_count = 0, etag = $2, last_modified = $3 WHERE id = $1;

-- name: MarkSourceFailed :one
UPDATE sources SET failure_count = failure_count + 1,
  next_fetch_at = now() + make_interval(secs => LEAST(poll_seconds * power(2, LEAST(failure_count + 1, 10)), 21600))
WHERE id = $1
RETURNING failure_count;
