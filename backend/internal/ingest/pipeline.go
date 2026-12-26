package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/article"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/rag"
	"github.com/rjrajnish/newspulse-ai/backend/internal/source"
	"github.com/rjrajnish/newspulse-ai/backend/internal/story"
)

const (
	Stream      = "articles.new"
	DeadStream  = "articles.dead"
	Group       = "indexers"
	MaxAttempts = 5
	// FlagAfter is the number of failures in a row after which the admin page flags a feed.
	FlagAfter = 5

	streamMaxLen = 100_000
	jobTimeout   = 3 * time.Minute
	stuckAfter   = 5 * time.Minute
)

// Publish announces an article on the stream.
func Publish(ctx context.Context, rdb *redis.Client, id int64) error {
	if err := rdb.XAdd(ctx, &redis.XAddArgs{Stream: Stream, MaxLen: streamMaxLen, Approx: true,
		Values: map[string]any{"article_id": id}}).Err(); err != nil {
		return fmt.Errorf("publish article %d: %w", id, err)
	}
	return nil
}

// Collector finds due feeds, downloads them and stores new articles.
type Collector struct {
	Sources  *source.Repository
	Articles *article.Repository
	Redis    *redis.Client
	Fetcher  *Fetcher
	Workers  int
}

// Run polls until ctx ends, then waits for running fetches.
func (c *Collector) Run(ctx context.Context) {
	jobs := make(chan db.Source)
	var wg sync.WaitGroup
	for range c.Workers {
		wg.Go(func() {
			for src := range jobs {
				jobCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
				if err := c.Collect(jobCtx, src); err != nil {
					slog.Warn("feed failed", "source_id", src.ID, "error", err)
				}
				cancel()
			}
		})
	}
	every(ctx, 5*time.Second, func() {
		due, err := c.Sources.ClaimDueSources(ctx, int32(c.Workers*2))
		if err != nil {
			slog.Error("claim due sources", "error", err)
			return
		}
		for _, s := range due {
			jobs <- s // Claimed work is always handed over, even during shutdown.
		}
	})
	close(jobs)
	wg.Wait()
}

// Collect handles one feed.
func (c *Collector) Collect(ctx context.Context, src db.Source) error {
	got, n, err := c.collect(ctx, src)
	if err != nil {
		platform.FeedFetches.WithLabelValues("error").Inc()
		failures, dbErr := c.Sources.MarkSourceFailed(ctx, src.ID)
		if failures == FlagAfter {
			slog.Error("feed keeps failing and needs an admin", "source_id", src.ID, "name", src.Name)
		}
		return errors.Join(err, dbErr)
	}
	result := "ok"
	if got.NotModified {
		result = "not_modified"
	}
	platform.FeedFetches.WithLabelValues(result).Inc()
	slog.Info("feed fetched", "source_id", src.ID, "result", result, "new_articles", n)
	// The validators are saved only after every item is stored, so a crash cannot skip items.
	return c.Sources.MarkSourceFetched(ctx, db.MarkSourceFetchedParams{ID: src.ID, Etag: got.ETag, LastModified: got.LastModified})
}

func (c *Collector) collect(ctx context.Context, src db.Source) (Fetched, int, error) {
	got, err := c.Fetcher.Fetch(ctx, src)
	if err != nil || got.NotModified {
		return got, 0, err
	}
	items, err := Parse(got.Body, src, time.Now())
	if err != nil {
		return got, 0, err
	}
	n := 0
	for _, it := range items {
		id, isNew, err := c.Articles.Insert(ctx, it)
		if err != nil {
			return got, n, err
		}
		if !isNew {
			continue
		}
		n++
		if err := Publish(ctx, c.Redis, id); err != nil {
			slog.Warn("publish failed, the sweeper will requeue it", "error", err)
		}
	}
	return got, n, nil
}

// Indexer consumes the stream: chunk, embed, cluster, acknowledge.
type Indexer struct {
	Articles  *article.Repository
	Stories   *story.Repository
	Embedder  llm.Embedder
	Redis     *redis.Client
	Threshold float64
	Workers   int
	Name      string        // Unique consumer name.
	MinIdle   time.Duration // How long a message may be silent before another worker takes it.
}

// EnsureGroup creates the consumer group.
func (x *Indexer) EnsureGroup(ctx context.Context) error {
	err := x.Redis.XGroupCreateMkStream(ctx, Stream, Group, "0").Err()
	if err != nil && !redis.HasErrorPrefix(err, "BUSYGROUP") {
		return fmt.Errorf("create consumer group: %w", err)
	}
	return nil
}

// Run consumes until ctx ends, then finishes the messages in hand.
func (x *Indexer) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for i := range x.Workers {
		wg.Go(func() {
			name := fmt.Sprintf("%s-%d", x.Name, i)
			for ctx.Err() == nil {
				if err := x.ReadOnce(ctx, name, 5*time.Second); err != nil && ctx.Err() == nil {
					slog.Warn("read stream", "error", err)
					if redis.HasErrorPrefix(err, "NOGROUP") { // Redis was wiped or restarted empty.
						if err := x.EnsureGroup(ctx); err != nil {
							slog.Warn("recreate consumer group", "error", err)
						}
					}
					wait(ctx, 2*time.Second)
				}
			}
		})
	}
	wg.Go(func() {
		every(ctx, 15*time.Second, func() {
			if err := x.Reclaim(ctx, x.Name+"-reclaim"); err != nil && ctx.Err() == nil {
				slog.Warn("reclaim messages", "error", err)
			}
			x.reportLag(ctx)
		})
	})
	wg.Wait()
}

// ReadOnce takes one new message and processes it.
func (x *Indexer) ReadOnce(ctx context.Context, consumer string, block time.Duration) error {
	res, err := x.Redis.XReadGroup(ctx, &redis.XReadGroupArgs{Group: Group, Consumer: consumer,
		Streams: []string{Stream, ">"}, Count: 1, Block: block}).Result()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("xreadgroup: %w", err)
	}
	for _, s := range res {
		for _, m := range s.Messages {
			x.handle(ctx, m, 1)
		}
	}
	return nil
}

// Reclaim takes over messages whose worker crashed or failed. After MaxAttempts they go to the dead stream.
func (x *Indexer) Reclaim(ctx context.Context, consumer string) error {
	start := "0-0"
	for {
		msgs, next, err := x.Redis.XAutoClaim(ctx, &redis.XAutoClaimArgs{Stream: Stream, Group: Group, Consumer: consumer,
			MinIdle: x.MinIdle, Start: start, Count: 10}).Result()
		if err != nil {
			return fmt.Errorf("xautoclaim: %w", err)
		}
		for _, m := range msgs {
			if ctx.Err() != nil {
				return nil
			}
			p, err := x.Redis.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: Stream, Group: Group, Start: m.ID, End: m.ID, Count: 1}).Result()
			if err != nil {
				return fmt.Errorf("xpending: %w", err)
			}
			attempt := int64(2)
			if len(p) == 1 {
				attempt = p[0].RetryCount // Includes this delivery.
			}
			x.handle(ctx, m, attempt)
		}
		if next == "0-0" || next == "" {
			return nil
		}
		start = next
	}
}

func (x *Indexer) handle(ctx context.Context, m redis.XMessage, attempt int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), jobTimeout) // Shutdown lets the job finish.
	defer cancel()
	raw, _ := m.Values["article_id"].(string)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		x.bury(ctx, m, 0, fmt.Errorf("bad message: %w", err))
		return
	}
	if attempt > MaxAttempts { // The worker crashed on the last attempt, before it could record a failure.
		x.bury(ctx, m, id, errors.New("the worker crashed on every attempt"))
		return
	}
	err = x.Index(ctx, id)
	switch {
	case err == nil:
		platform.ArticlesIndexed.WithLabelValues("ok").Inc()
		x.ack(ctx, m)
	case errors.Is(err, llm.ErrUnavailable):
		// An outage is not the article's fault. It stays pending and the sweeper requeues it.
		platform.ArticlesIndexed.WithLabelValues("deferred").Inc()
		slog.Warn("embedding unavailable, article deferred", "article_id", id)
		x.ack(ctx, m)
	case attempt >= MaxAttempts:
		x.bury(ctx, m, id, err)
	default:
		platform.ArticlesIndexed.WithLabelValues("retry").Inc()
		slog.Warn("index article", "article_id", id, "attempt", attempt, "error", err) // Not acknowledged, so Reclaim retries it.
	}
}

func (x *Indexer) ack(ctx context.Context, m redis.XMessage) {
	if err := x.Redis.XAck(ctx, Stream, Group, m.ID).Err(); err != nil {
		slog.Warn("xack failed, the message will be redelivered", "id", m.ID, "error", err)
	}
}

func (x *Indexer) bury(ctx context.Context, m redis.XMessage, id int64, cause error) {
	platform.ArticlesIndexed.WithLabelValues("dead").Inc()
	slog.Error("article moved to the dead-letter stream", "article_id", id, "error", cause)
	if id != 0 {
		if err := x.Articles.SetArticleFailed(ctx, id); err != nil {
			slog.Error("mark article failed", "article_id", id, "error", err)
			return // Keep the message, so this is tried again.
		}
	}
	if err := x.Redis.XAdd(ctx, &redis.XAddArgs{Stream: DeadStream, MaxLen: 10_000, Approx: true,
		Values: map[string]any{"article_id": id, "error": cause.Error()}}).Err(); err != nil {
		slog.Error("write dead-letter stream", "error", err)
		return
	}
	x.ack(ctx, m)
}

// Index makes one article searchable. It is safe to repeat.
func (x *Indexer) Index(ctx context.Context, id int64) error {
	a, err := x.Articles.GetArticle(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // Deleted since it was queued.
	}
	if err != nil {
		return fmt.Errorf("load article: %w", err)
	}
	if a.Status != "pending" {
		return nil
	}
	chunks := rag.Split(a.Title + "\n\n" + a.Content)
	if len(chunks) == 0 {
		return errors.New("the article has no text")
	}
	texts := make([]string, len(chunks))
	for i, c := range chunks {
		texts[i] = rag.EmbedText(a.Title, a.PublishedAt, c)
	}
	vecs, err := x.Embedder.Embed(ctx, texts)
	if err != nil {
		return fmt.Errorf("embed article: %w", err)
	}
	return x.Stories.Index(ctx, id, chunks, vecs, x.Embedder.Model(), x.Threshold)
}

func (x *Indexer) reportLag(ctx context.Context) {
	groups, err := x.Redis.XInfoGroups(ctx, Stream).Result()
	if err != nil {
		return
	}
	for _, g := range groups {
		if g.Name == Group {
			platform.StreamLag.Set(float64(max(g.Lag, 0) + g.Pending))
		}
	}
}

// Sweeper requeues articles that were stored but never indexed.
type Sweeper struct {
	Articles *article.Repository
	Redis    *redis.Client
	Age      time.Duration
}

func (s *Sweeper) Run(ctx context.Context) {
	every(ctx, time.Minute, func() {
		if n, err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("sweep", "error", err)
		} else if n > 0 {
			slog.Info("requeued stuck articles", "count", n)
		}
	})
}

// Sweep requeues each stuck article at most once per interval, so a backlog does not grow the stream.
func (s *Sweeper) Sweep(ctx context.Context) (int, error) {
	age := s.Age
	if age == 0 {
		age = stuckAfter
	}
	ids, err := s.Articles.Stuck(ctx, age, 1000)
	if err != nil {
		return 0, fmt.Errorf("list stuck articles: %w", err)
	}
	n := 0
	for _, id := range ids {
		key := fmt.Sprintf("sweep:%d", id)
		first, err := s.Redis.SetNX(ctx, key, 1, max(age, time.Second)).Result()
		if err != nil {
			return n, fmt.Errorf("mark swept: %w", err)
		}
		if !first {
			continue
		}
		if err := Publish(ctx, s.Redis, id); err != nil {
			s.Redis.Del(ctx, key)
			return n, err
		}
		n++
	}
	return n, nil
}

// every runs fn now and then on each tick until ctx ends.
func every(ctx context.Context, d time.Duration, fn func()) {
	for ctx.Err() == nil {
		fn()
		wait(ctx, d)
	}
}

func wait(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
