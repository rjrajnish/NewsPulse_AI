// Package llm hides the model providers behind small interfaces and adds
// retries, fallback, circuit breaking, budgets and usage tracking.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Features label usage rows, so cost can be split by what caused it.
const (
	FeatureRewrite    = "query_rewrite"
	FeatureAnswer     = "answer"
	FeatureDraft      = "draft"
	FeatureClaims     = "claim_extraction"
	FeatureClaimCheck = "claim_check"
	FeatureEmbed      = "embedding"
)

type Tier int

const (
	Fast Tier = iota
	Strong
)

type Message struct {
	Role    string // "user" or "assistant"
	Content string
}

type ChatRequest struct {
	Feature     string
	UserID      int64
	Tier        Tier
	Messages    []Message
	Temperature float64
	JSON        bool
	MaxTokens   int // Includes hidden reasoning tokens on some models, so keep it generous.
}

type Usage struct {
	Provider, Model           string
	InputTokens, OutputTokens int
}

type ChatResponse struct {
	Text  string
	Usage Usage
}

type ChatProvider interface {
	Name() string
	Generate(ctx context.Context, req ChatRequest) (ChatResponse, error)
	Stream(ctx context.Context, req ChatRequest, onToken func(string) error) (Usage, error)
}

type Embedder interface {
	Model() string
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

var (
	// ErrUnavailable means no provider could serve the request.
	ErrUnavailable = errors.New("no LLM provider is available")
	// ErrBudget means the user has used their daily tokens.
	ErrBudget = errors.New("daily token budget reached")
)

// APIError is a non-2xx provider response. It never contains the API key.
type APIError struct {
	Provider string
	Status   int
	Body     string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s returned %d: %s", e.Provider, e.Status, e.Body)
}

func (e *APIError) retryable() bool { return e.Status == 429 || e.Status >= 500 }

// callbackError marks an error from the caller's onToken, which is not the provider's fault.
type callbackError struct{ err error }

func (e callbackError) Error() string { return e.err.Error() }
func (e callbackError) Unwrap() error { return e.err }

// EstimateTokens is a rough count for text whose real usage is not reported.
func EstimateTokens(s string) int { return len([]rune(s))/4 + 1 }

// DecodeJSON strictly parses a model's JSON reply, tolerating a Markdown code fence.
func DecodeJSON(text string, into any) error {
	text = strings.TrimSpace(text)
	if rest, ok := strings.CutPrefix(text, "```"); ok {
		rest = strings.TrimPrefix(rest, "json")
		text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "```"))
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if dec.More() {
		return errors.New("invalid JSON: unexpected text after the object")
	}
	return nil
}
