-- name: LockClustering :exec
SELECT pg_advisory_xact_lock(728001);

-- name: NearestStory :one
SELECT id, centroid, article_count, (1 - (centroid <=> sqlc.arg('vec')::vector))::float8 AS similarity
FROM stories WHERE last_seen_at >= now() - interval '48 hours'
ORDER BY centroid <=> sqlc.arg('vec')::vector LIMIT 1;

-- name: CreateStory :one
INSERT INTO stories (title, centroid) VALUES ($1, $2) RETURNING id;

-- name: JoinStory :exec
UPDATE stories SET centroid = $2, article_count = article_count + 1, last_seen_at = now() WHERE id = $1;

-- name: ListStories :many
SELECT s.id, s.title, s.article_count, s.trend_score, s.first_seen_at, s.last_seen_at,
       (SELECT count(DISTINCT a.source_id) FROM articles a WHERE a.story_id = s.id)::int AS source_count
FROM stories s
WHERE (sqlc.arg('language')::text = '' OR EXISTS (
         SELECT 1 FROM articles a WHERE a.story_id = s.id AND a.language = sqlc.arg('language')::text))
  AND (sqlc.narg('after_id')::bigint IS NULL
    OR (sqlc.arg('sort')::text = 'trending' AND (s.trend_score, s.id) < (sqlc.arg('after_score')::real, sqlc.narg('after_id')::bigint))
    OR (sqlc.arg('sort')::text = 'latest' AND (s.last_seen_at, s.id) < (sqlc.arg('after_seen')::timestamptz, sqlc.narg('after_id')::bigint)))
ORDER BY CASE WHEN sqlc.arg('sort')::text = 'trending' THEN s.trend_score END DESC NULLS LAST,
         CASE WHEN sqlc.arg('sort')::text = 'latest' THEN s.last_seen_at END DESC NULLS LAST,
         s.id DESC
LIMIT sqlc.arg('max_rows');

-- name: GetStory :one
SELECT s.id, s.title, s.article_count, s.trend_score, s.first_seen_at, s.last_seen_at,
       (SELECT count(DISTINCT a.source_id) FROM articles a WHERE a.story_id = s.id)::int AS source_count
FROM stories s WHERE s.id = $1;

-- name: ListStoryArticles :many
SELECT a.id, a.title, a.canonical_url AS url, left(a.content, 300)::text AS excerpt, a.language, a.published_at,
       a.source_id, s.name AS source_name
FROM articles a JOIN sources s ON s.id = a.source_id
WHERE a.story_id = $1 AND a.status = 'ready' ORDER BY a.published_at DESC, a.id DESC LIMIT 200;

-- name: TrendCounts :many
SELECT s.id, s.title,
       count(*) FILTER (WHERE a.published_at >= now() - interval '1 hour')::int AS last_hour,
       count(*)::int AS last_day,
       count(DISTINCT a.source_id)::int AS unique_sources
FROM stories s JOIN articles a ON a.story_id = s.id
WHERE a.published_at >= now() - interval '24 hours' AND a.status = 'ready'
GROUP BY s.id;

-- name: SetTrendScores :exec
UPDATE stories s SET trend_score = v.score
FROM (SELECT unnest(sqlc.arg('ids')::bigint[]) AS id, unnest(sqlc.arg('scores')::real[]) AS score) v
WHERE s.id = v.id AND s.trend_score <> v.score;

-- name: ClearStaleTrends :exec
UPDATE stories SET trend_score = 0 WHERE trend_score <> 0 AND NOT (id = ANY(sqlc.arg('active_ids')::bigint[]));

-- name: ClaimAlert :execrows
UPDATE stories SET last_alert_at = now()
WHERE id = $1 AND (last_alert_at IS NULL OR last_alert_at < now() - interval '1 hour');

-- name: InsertAlert :one
INSERT INTO alerts (story_id, score) VALUES ($1, $2) RETURNING *;

-- name: ListAlertsAfter :many
SELECT a.id, a.story_id, s.title, a.score, a.created_at
FROM alerts a JOIN stories s ON s.id = a.story_id WHERE a.id > $1 ORDER BY a.id LIMIT 200;

-- name: ListRecentAlerts :many
SELECT a.id, a.story_id, s.title, a.score, a.created_at
FROM alerts a JOIN stories s ON s.id = a.story_id
WHERE a.created_at >= now() - interval '24 hours' ORDER BY a.id DESC LIMIT 50;
