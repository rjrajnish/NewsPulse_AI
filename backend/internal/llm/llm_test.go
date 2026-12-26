package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
)

type memLedger struct {
	mu    sync.Mutex
	err   error
	usage []Usage
}

func (l *memLedger) Check(context.Context, int64) error { return l.err }
func (l *memLedger) Record(_ context.Context, _ int64, _ string, u Usage, _ time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.usage = append(l.usage, u)
}

func failing(id string, calls *int, err error) *Fake {
	return &Fake{ID: id, Reply: func(ChatRequest) (string, error) { *calls++; return "", err }}
}

func ask() ChatRequest { return ChatRequest{Messages: []Message{{Role: "user", Content: "hi"}}} }

func router(l Ledger, p ...ChatProvider) *Router {
	r := NewRouter(l, p...)
	r.backoff = time.Millisecond
	return r
}

func TestFallbackAfterRetries(t *testing.T) {
	calls := 0
	good := &Fake{ID: "good", Reply: func(ChatRequest) (string, error) { return "ok", nil }}
	l := &memLedger{}
	r := router(l, failing("bad", &calls, &APIError{Status: 503}), good)
	resp, err := r.Generate(context.Background(), ask())
	if err != nil || resp.Text != "ok" || calls != 3 {
		t.Fatalf("resp %+v, err %v, calls %d (want 3)", resp, err, calls)
	}
	if len(l.usage) != 1 || l.usage[0].Provider != "good" {
		t.Errorf("usage = %+v", l.usage)
	}
	// Two more failures open the breaker, after which the bad provider is skipped.
	for range 3 {
		if _, err := r.Generate(context.Background(), ask()); err != nil {
			t.Fatal(err)
		}
	}
	if calls != breakerThreshold {
		t.Errorf("breaker let %d calls through, want %d", calls, breakerThreshold)
	}
}

func TestClientErrorsAreNotRetried(t *testing.T) {
	calls := 0
	_, err := router(&memLedger{}, failing("bad", &calls, &APIError{Status: 401})).Generate(context.Background(), ask())
	if !errors.Is(err, ErrUnavailable) || calls != 1 {
		t.Fatalf("err %v, calls %d", err, calls)
	}
}

func TestBudgetStopsTheCall(t *testing.T) {
	calls := 0
	_, err := router(&memLedger{err: ErrBudget}, failing("p", &calls, nil)).Generate(context.Background(), ask())
	if !errors.Is(err, ErrBudget) || calls != 0 {
		t.Fatalf("err %v, calls %d", err, calls)
	}
}

type brokenStream struct{ Fake }

func (b *brokenStream) Stream(_ context.Context, _ ChatRequest, on func(string) error) (Usage, error) {
	_ = on("partial")
	return Usage{Provider: "broken"}, io.ErrUnexpectedEOF
}

func TestNoFallbackAfterFirstToken(t *testing.T) {
	calls := 0
	l := &memLedger{}
	var got strings.Builder
	_, err := router(l, &brokenStream{}, failing("second", &calls, nil)).Stream(context.Background(), ask(),
		func(s string) error { got.WriteString(s); return nil })
	if err == nil || calls != 0 || got.String() != "partial" {
		t.Fatalf("err %v, calls %d, text %q", err, calls, got.String())
	}
	if len(l.usage) != 1 {
		t.Error("the interrupted stream was not charged")
	}
}

func TestBreakerProbe(t *testing.T) {
	b, now := &breaker{}, time.Now()
	for range breakerThreshold {
		b.record(false, now)
	}
	if b.allow(now) {
		t.Error("open breaker allowed a call")
	}
	later := now.Add(breakerCooldown + time.Second)
	if !b.allow(later) || b.allow(later) {
		t.Error("want exactly one probe after the cooldown")
	}
	b.record(true, later)
	if !b.allow(later) {
		t.Error("breaker did not close after success")
	}
}

func TestDecodeJSON(t *testing.T) {
	var v struct{ A int }
	if err := DecodeJSON("```json\n{\"a\": 2}\n```", &v); err != nil || v.A != 2 {
		t.Errorf("fenced: %v %+v", err, v)
	}
	for _, bad := range []string{"", "hello", `{"a":1} extra`, `{"b":1}`, `{"a":`} {
		if DecodeJSON(bad, &v) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

// The provider tests run against local servers that speak each wire format.
func TestProviderWireFormats(t *testing.T) {
	sse := map[string]string{
		"openai": `data: {"choices":[{"delta":{"content":"Hel"}}]}

data: {"choices":[{"delta":{"content":"lo"},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":2}}

data: [DONE]
`,
		"gemini": `data: {"candidates":[{"content":{"parts":[{"text":"hmm","thought":true},{"text":"Hel"}]}}]}

data: {"candidates":[{"content":{"parts":[{"text":"lo"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":1,"thoughtsTokenCount":1}}
`,
		"anthropic": `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":5}}}

event: content_block_delta
data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"Hel"}}

event: content_block_delta
data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"lo"}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":2}}
`}
	plain := map[string]string{
		"openai":    `{"choices":[{"message":{"content":"Hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`,
		"gemini":    `{"candidates":[{"content":{"parts":[{"text":"Hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2}}`,
		"anthropic": `{"content":[{"type":"text","text":"Hello"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`,
	}
	for name := range sse {
		t.Run(name, func(t *testing.T) {
			truncated := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if strings.Contains(string(raw), "temperature") {
					t.Error("temperature was sent although it is turned off")
				}
				body := plain[name]
				if strings.Contains(string(raw), `"stream":true`) || strings.Contains(r.URL.Path, "stream") {
					body = sse[name]
				}
				if truncated {
					body, _, _ = strings.Cut(body, "lo")
					body = strings.TrimSuffix(body[:strings.LastIndex(body, "data:")], "\n")
				}
				_, _ = io.WriteString(w, body)
			}))
			defer srv.Close()
			b := httpBase{name: name, key: "k", fast: "m", strong: "m", client: srv.Client()}
			p := map[string]ChatProvider{"openai": &openAI{b, srv.URL}, "gemini": &gemini{b, srv.URL}, "anthropic": &anthropic{b, srv.URL}}[name]
			r, err := p.Generate(context.Background(), ask())
			if err != nil || r.Text != "Hello" || r.Usage.InputTokens != 5 || r.Usage.OutputTokens != 2 {
				t.Errorf("generate: %+v, %v", r, err)
			}
			var got strings.Builder
			on := func(s string) error { got.WriteString(s); return nil }
			u, err := p.Stream(context.Background(), ask(), on)
			if err != nil || got.String() != "Hello" || u.InputTokens != 5 || u.OutputTokens != 2 {
				t.Errorf("stream: %q %+v %v", got.String(), u, err)
			}
			truncated = true
			if _, err := p.Stream(context.Background(), ask(), on); !errors.Is(err, errTruncated) {
				t.Errorf("a cut-off stream returned %v", err)
			}
		})
	}
}

func TestEmbedderValidation(t *testing.T) {
	size := config.EmbeddingDims
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		v := make([]float32, size)
		v[0] = 3
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": []any{map[string]any{"values": v}}})
	}))
	defer srv.Close()
	e := NewResilientEmbedder("gemini", &geminiEmbedder{httpBase{name: "gemini", client: srv.Client()}, "m", srv.URL}, &memLedger{})
	v, err := e.Embed(context.Background(), []string{"a"})
	if err != nil || v[0][0] != 1 {
		t.Fatalf("want a normalized vector, got %v %v", v, err)
	}
	size = 5
	if _, err := e.Embed(context.Background(), []string{"a"}); err == nil {
		t.Error("accepted a vector of the wrong size")
	}
}
