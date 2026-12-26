package httpapi

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
)

// User is the authenticated caller.
type User struct {
	ID   int64
	Role string
}

func (u User) IsAdmin() bool { return u.Role == "admin" }

// CurrentUser returns the caller. It is only valid behind RequireAuth.
func CurrentUser(c *gin.Context) User { return c.MustGet("user").(User) }

// Groups are the route groups that features attach to.
type Groups struct {
	Root   *gin.Engine
	Public *gin.RouterGroup // /api/v1 without auth
	Editor *gin.RouterGroup // /api/v1 for any signed-in user
	Admin  *gin.RouterGroup // /api/v1/admin
}

type Options struct {
	Pool           *pgxpool.Pool
	Redis          *redis.Client
	Verify         func(token string) (User, error)
	RatePerMinute  int
	TrustedProxies []string
}

// New builds the engine, the shared middleware and the operational endpoints.
func New(o Options) (Groups, error) {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.ContextWithFallback = true // Lets handlers pass *gin.Context as a cancellable context.Context.
	if err := r.SetTrustedProxies(o.TrustedProxies); err != nil {
		return Groups{}, fmt.Errorf("trusted proxies: %w", err)
	}
	r.Use(requestID, observe, recoverPanic, limitBody)
	r.NoRoute(func(c *gin.Context) { Fail(c, NotFound("The page")) })
	r.GET("/healthz", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) })
	r.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c, 2*time.Second)
		defer cancel()
		status, body := http.StatusOK, gin.H{"postgres": "ok", "redis": "ok"}
		if err := o.Redis.Ping(ctx).Err(); err != nil {
			body["redis"] = "down" // Browsing still works, so stay in rotation.
		}
		if err := o.Pool.Ping(ctx); err != nil {
			status, body["postgres"] = http.StatusServiceUnavailable, "down"
		}
		c.JSON(status, body)
	})
	r.GET("/metrics", gin.WrapH(promhttp.Handler()))

	public := r.Group("/api/v1")
	editor := r.Group("/api/v1", requireAuth(o.Verify), rateLimit(o.Redis, o.RatePerMinute))
	admin := editor.Group("/admin", requireAdmin)
	return Groups{Root: r, Public: public, Editor: editor, Admin: admin}, nil
}

func requestID(c *gin.Context) {
	id := "req_" + strings.ToLower(rand.Text()[:12])
	c.Set("request_id", id)
	c.Header("X-Request-ID", id)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Next()
}

func observe(c *gin.Context) {
	start := time.Now()
	c.Next()
	route := c.FullPath()
	if route == "" {
		route = "unmatched"
	}
	status := fmt.Sprintf("%d", c.Writer.Status())
	platform.HTTPDuration.WithLabelValues(c.Request.Method, route, status).Observe(time.Since(start).Seconds())
	if route != "/healthz" && route != "/readyz" && route != "/metrics" {
		slog.Info("http", "request_id", c.GetString("request_id"), "method", c.Request.Method, "route", route,
			"status", c.Writer.Status(), "ms", time.Since(start).Milliseconds())
	}
}

func recoverPanic(c *gin.Context) {
	defer func() {
		if v := recover(); v != nil {
			err := fmt.Errorf("panic: %v", v)
			if c.Writer.Written() {
				slog.Error("panic after response started", "request_id", c.GetString("request_id"), "error", err)
				c.Abort()
				return
			}
			Fail(c, err)
		}
	}()
	c.Next()
}

func limitBody(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)
	c.Next()
}

func requireAuth(verify func(string) (User, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok {
			Fail(c, Unauthorized("Please log in."))
			return
		}
		u, err := verify(token)
		if err != nil {
			Fail(c, Unauthorized("Your session has expired."))
			return
		}
		c.Set("user", u)
		c.Next()
	}
}

func requireAdmin(c *gin.Context) {
	if !CurrentUser(c).IsAdmin() {
		Fail(c, &Error{http.StatusForbidden, "FORBIDDEN", "Only admins can do this."})
		return
	}
	c.Next()
}

func rateLimit(rdb *redis.Client, limit int) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := Allow(c, rdb, fmt.Sprintf("rate:%d", CurrentUser(c).ID), limit); err != nil {
			Fail(c, err)
			return
		}
		c.Next()
	}
}

// Allow counts one hit in the current minute. It lets requests through if Redis is down.
func Allow(ctx context.Context, rdb *redis.Client, prefix string, limit int) error {
	now := time.Now()
	key := fmt.Sprintf("%s:%d", prefix, now.Unix()/60)
	ctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	pipe := rdb.Pipeline()
	n := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 2*time.Minute)
	if _, err := pipe.Exec(ctx); err != nil {
		slog.Warn("rate limiter unavailable", "error", err)
		return nil
	}
	if n.Val() > int64(limit) {
		return &Error{http.StatusTooManyRequests, "RATE_LIMITED", fmt.Sprintf("Try again in %d seconds.", 60-now.Second())}
	}
	return nil
}
