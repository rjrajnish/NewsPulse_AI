-- name: InsertUsage :exec
INSERT INTO llm_usage (user_id, feature, provider, model, input_tokens, output_tokens, cost_usd, latency_ms)
VALUES ($1, $2, $3, $4, $5, $6, (sqlc.arg('cost_usd')::float8)::numeric(12,6), $7);

-- name: BudgetStatus :one
SELECT u.daily_token_limit,
       COALESCE((SELECT sum(l.input_tokens + l.output_tokens) FROM llm_usage l
                 WHERE l.user_id = u.id AND l.created_at >= date_trunc('day', now())), 0)::bigint AS used
FROM users u WHERE u.id = $1;

-- name: UsageByDay :many
SELECT to_char(date_trunc('day', created_at), 'YYYY-MM-DD')::text AS day, feature, provider, model,
       count(*)::bigint AS calls, sum(input_tokens)::bigint AS input_tokens, sum(output_tokens)::bigint AS output_tokens,
       sum(cost_usd)::float8 AS cost_usd, avg(latency_ms)::float8 AS avg_latency_ms
FROM llm_usage WHERE created_at >= sqlc.arg('from_date')::timestamptz AND created_at < sqlc.arg('to_date')::timestamptz
GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3, 4;
