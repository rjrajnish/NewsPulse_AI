package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

const (
	maxRetries       = 2
	breakerThreshold = 5
	breakerCooldown  = 30 * time.Second
	callTimeout      = 90 * time.Second
)

// breaker opens after consecutive failures and lets one probe through after a cooldown.
type breaker struct {
	mu       sync.Mutex
	failures int
	openTill time.Time
}

func (b *breaker) allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failures < breakerThreshold {
		return true
	}
	if now.Before(b.openTill) {
		return false
	}
	b.openTill = now.Add(breakerCooldown) // Everyone else waits while this probe runs.
	return true
}

func (b *breaker) record(ok bool, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ok {
		b.failures = 0
		return
	}
	if b.failures++; b.failures >= breakerThreshold {
		b.openTill = now.Add(breakerCooldown)
	}
}

// Ledger checks budgets and stores usage.
type Ledger interface {
	Check(ctx context.Context, userID int64) error
	Record(ctx context.Context, userID int64, feature string, u Usage, latency time.Duration)
}

// Router tries providers in order. It implements ChatProvider itself.
type Router struct {
	providers []ChatProvider
	breakers  []*breaker
	ledger    Ledger
	backoff   time.Duration
}

func NewRouter(ledger Ledger, providers ...ChatProvider) *Router {
	r := &Router{providers: providers, ledger: ledger, backoff: 500 * time.Millisecond}
	for range providers {
		r.breakers = append(r.breakers, &breaker{})
	}
	return r
}

func (r *Router) Name() string { return "router" }

func (r *Router) Generate(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	var resp ChatResponse
	err := r.run(ctx, req, func(ctx context.Context, p ChatProvider) (Usage, bool, error) {
		var err error
		resp, err = p.Generate(ctx, req)
		return resp.Usage, false, err
	})
	return resp, err
}

func (r *Router) Stream(ctx context.Context, req ChatRequest, onToken func(string) error) (Usage, error) {
	var usage Usage
	err := r.run(ctx, req, func(ctx context.Context, p ChatProvider) (Usage, bool, error) {
		var out strings.Builder
		var err error
		usage, err = p.Stream(ctx, req, func(tok string) error {
			if tok == "" {
				return nil
			}
			out.WriteString(tok)
			if err := onToken(tok); err != nil {
				return callbackError{err}
			}
			return nil
		})
		if usage.OutputTokens == 0 && out.Len() > 0 { // An interrupted stream still costs money.
			usage.OutputTokens = EstimateTokens(out.String())
			if usage.InputTokens == 0 {
				for _, m := range req.Messages {
					usage.InputTokens += EstimateTokens(m.Content)
				}
			}
		}
		return usage, out.Len() > 0, err
	})
	return usage, err
}

// run applies budget, breaker, retry and fallback. The call reports whether output already
// reached the user; after that, switching provider would mix two answers.
func (r *Router) run(ctx context.Context, req ChatRequest, call func(context.Context, ChatProvider) (Usage, bool, error)) error {
	if err := r.ledger.Check(ctx, req.UserID); err != nil {
		return err
	}
	var lastErr error
	for i, p := range r.providers {
		for attempt := 0; attempt <= maxRetries; attempt++ {
			if !r.breakers[i].allow(time.Now()) {
				break
			}
			start := time.Now()
			callCtx, cancel := context.WithTimeout(ctx, callTimeout)
			usage, emitted, err := call(callCtx, p)
			cancel()
			if usage.InputTokens+usage.OutputTokens > 0 {
				r.ledger.Record(ctx, req.UserID, req.Feature, usage, time.Since(start))
			}
			if err == nil {
				r.breakers[i].record(true, time.Now())
				platform.LLMCalls.WithLabelValues(p.Name(), "ok").Inc()
				return nil
			}
			var cb callbackError
			if ctx.Err() != nil || errors.As(err, &cb) {
				return err // The caller went away; do not blame the provider.
			}
			lastErr = err
			r.breakers[i].record(false, time.Now())
			platform.LLMCalls.WithLabelValues(p.Name(), "error").Inc()
			slog.Warn("llm call failed", "provider", p.Name(), "feature", req.Feature, "attempt", attempt+1, "error", err)
			if emitted {
				return fmt.Errorf("stream interrupted: %w", err)
			}
			if !retryable(err) || attempt == maxRetries {
				break
			}
			if err := sleep(ctx, jitter(r.backoff<<attempt)); err != nil {
				return err
			}
		}
	}
	if lastErr == nil {
		return ErrUnavailable
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, lastErr)
}

func retryable(err error) bool {
	var api *APIError
	if errors.As(err, &api) {
		return api.retryable()
	}
	return true // Network errors and timeouts.
}

func jitter(d time.Duration) time.Duration { return d/2 + rand.N(d/2+1) }

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// ResilientEmbedder adds retries, a breaker, validation, normalization and usage to an Embedder.
type ResilientEmbedder struct {
	inner    Embedder
	provider string
	ledger   Ledger
	breaker  breaker
	backoff  time.Duration
}

func NewResilientEmbedder(provider string, inner Embedder, ledger Ledger) *ResilientEmbedder {
	return &ResilientEmbedder{inner: inner, provider: provider, ledger: ledger, backoff: 500 * time.Millisecond}
}

func (e *ResilientEmbedder) Model() string { return e.inner.Model() }

func (e *ResilientEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	const batch = 64
	out := make([][]float32, 0, len(texts))
	for len(texts) > 0 {
		n := min(batch, len(texts))
		vecs, err := e.embedBatch(ctx, texts[:n])
		if err != nil {
			return nil, err
		}
		out = append(out, vecs...)
		texts = texts[n:]
	}
	return out, nil
}

func (e *ResilientEmbedder) embedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if !e.breaker.allow(time.Now()) {
			break
		}
		start := time.Now()
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		vecs, err := e.inner.Embed(callCtx, texts)
		cancel()
		if err == nil {
			e.breaker.record(true, time.Now())
			tokens := 0
			for _, t := range texts {
				tokens += EstimateTokens(t)
			}
			e.ledger.Record(ctx, 0, FeatureEmbed, Usage{Provider: e.provider, Model: e.Model(), InputTokens: tokens}, time.Since(start))
			return checkVectors(vecs, len(texts))
		}
		if ctx.Err() != nil {
			return nil, err
		}
		lastErr = err
		e.breaker.record(false, time.Now())
		var api *APIError
		if errors.As(err, &api) && api.Status == 400 {
			return nil, fmt.Errorf("embed: %w", err) // Bad input, not an outage.
		}
		if !retryable(err) || attempt == maxRetries {
			break
		}
		if err := sleep(ctx, jitter(e.backoff<<attempt)); err != nil {
			return nil, err
		}
	}
	if lastErr == nil {
		return nil, ErrUnavailable
	}
	return nil, fmt.Errorf("%w: %w", ErrUnavailable, lastErr)
}

func checkVectors(vecs [][]float32, want int) ([][]float32, error) {
	if len(vecs) != want {
		return nil, fmt.Errorf("embedder returned %d vectors for %d texts", len(vecs), want)
	}
	for i, v := range vecs {
		if len(v) != config.EmbeddingDims {
			return nil, fmt.Errorf("embedding has %d values, want %d", len(v), config.EmbeddingDims)
		}
		if !Normalize(vecs[i]) {
			return nil, errors.New("embedder returned a zero vector")
		}
	}
	return vecs, nil
}

// DBLedger is the Postgres Ledger.
type DBLedger struct {
	q      *db.Queries
	prices map[string]config.Price
}

func NewDBLedger(q *db.Queries, prices map[string]config.Price) *DBLedger {
	return &DBLedger{q: q, prices: prices}
}

func (l *DBLedger) Check(ctx context.Context, userID int64) error {
	if userID == 0 {
		return nil
	}
	b, err := l.q.BudgetStatus(ctx, userID)
	if err != nil {
		return fmt.Errorf("check budget: %w", err)
	}
	if b.Used >= int64(b.DailyTokenLimit) {
		return ErrBudget
	}
	return nil
}

// Record saves usage even when the request was cancelled, because the tokens were still spent.
func (l *DBLedger) Record(ctx context.Context, userID int64, feature string, u Usage, latency time.Duration) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	price := l.prices[u.Model]
	cost := (float64(u.InputTokens)*price.Input + float64(u.OutputTokens)*price.Output) / 1e6
	platform.LLMCost.WithLabelValues(u.Provider, feature).Add(cost)
	var uid *int64
	if userID != 0 {
		uid = &userID
	}
	if err := l.q.InsertUsage(ctx, db.InsertUsageParams{UserID: uid, Feature: feature, Provider: u.Provider, Model: u.Model,
		InputTokens: int32(u.InputTokens), OutputTokens: int32(u.OutputTokens), CostUsd: cost, LatencyMs: int32(latency.Milliseconds())}); err != nil {
		slog.Error("save llm usage", "error", err)
	}
}
