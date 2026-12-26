// Package app wires the features together. Both the API binary and the tests use it.
package app

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/admin"
	"github.com/rjrajnish/newspulse-ai/backend/internal/auth"
	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/draft"
	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/rag"
	"github.com/rjrajnish/newspulse-ai/backend/internal/realtime"
	"github.com/rjrajnish/newspulse-ai/backend/internal/source"
	"github.com/rjrajnish/newspulse-ai/backend/internal/story"
)

// NewAPI builds the router and the hub. The caller runs the hub.
func NewAPI(cfg config.Config, pool *pgxpool.Pool, rdb *redis.Client, chat llm.ChatProvider, emb llm.Embedder) (httpapi.Groups, *realtime.Hub, error) {
	q := db.New(pool)
	authSvc := auth.NewService(auth.NewRepository(q), cfg.JWTSecret)
	g, err := httpapi.New(httpapi.Options{Pool: pool, Redis: rdb, Verify: authSvc.Verify,
		RatePerMinute: cfg.RateLimitPerMinute, TrustedProxies: cfg.TrustedProxies})
	if err != nil {
		return g, nil, err
	}
	hub := realtime.NewHub(rdb, cfg.AllowedOrigins)
	ragRepo := rag.NewRepository(pool)
	retriever := rag.NewRetriever(ragRepo, emb, rdb)

	auth.NewHandler(authSvc, rdb, cfg.CookieSecure).Register(g)
	story.NewHandler(story.NewService(story.NewRepository(pool), rdb)).Register(g)
	rag.NewHandler(rag.NewService(ragRepo, retriever, chat, cfg.MinSimilarity)).Register(g)
	draft.NewHandler(draft.NewService(draft.NewRepository(pool), chat, retriever)).Register(g)
	source.NewHandler(source.NewService(source.NewRepository(q))).Register(g)
	admin.NewHandler(admin.NewService(admin.NewRepository(q))).Register(g)
	hub.Register(g)
	return g, hub, nil
}
