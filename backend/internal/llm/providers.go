package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
)

// New builds the router and embedder described by the configuration.
func New(cfg config.Config, ledger Ledger) (*Router, *ResilientEmbedder) {
	var chats []ChatProvider
	for _, p := range cfg.Providers {
		chats = append(chats, newProvider(p, cfg.UseTemperature))
	}
	var emb Embedder
	base := httpBase{name: cfg.EmbeddingProvider.Name, key: cfg.EmbeddingProvider.APIKey, client: newClient()}
	switch cfg.EmbeddingProvider.Name {
	case "openai":
		emb = &openAIEmbedder{base, cfg.EmbeddingModel, openAIURL}
	case "gemini":
		emb = &geminiEmbedder{base, cfg.EmbeddingModel, geminiURL}
	default:
		emb = FakeEmbedder{}
	}
	return NewRouter(ledger, chats...), NewResilientEmbedder(cfg.EmbeddingProvider.Name, emb, ledger)
}

const (
	openAIURL    = "https://api.openai.com/v1"
	geminiURL    = "https://generativelanguage.googleapis.com/v1beta"
	anthropicURL = "https://api.anthropic.com/v1"
	defaultMax   = 8192
)

func newProvider(p config.Provider, useTemp bool) ChatProvider {
	b := httpBase{name: p.Name, key: p.APIKey, fast: p.FastModel, strong: p.StrongModel, useTemp: useTemp, client: newClient()}
	switch p.Name {
	case "openai":
		return &openAI{b, openAIURL}
	case "gemini":
		return &gemini{b, geminiURL}
	case "anthropic":
		return &anthropic{b, anthropicURL}
	}
	return &Fake{}
}

func newClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 60 * time.Second
	return &http.Client{Transport: t}
}

type httpBase struct {
	name, key, fast, strong string
	useTemp                 bool
	client                  *http.Client
}

func (b httpBase) Name() string { return b.name }

func (b httpBase) model(t Tier) string {
	if t == Strong {
		return b.strong
	}
	return b.fast
}

func (b httpBase) temp(req ChatRequest) *float64 {
	if !b.useTemp {
		return nil
	}
	return &req.Temperature
}

func maxTokens(req ChatRequest) int {
	if req.MaxTokens > 0 {
		return req.MaxTokens
	}
	return defaultMax
}

func (b httpBase) post(ctx context.Context, url string, headers map[string]string, body any) (io.ReadCloser, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call %s: %w", b.name, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return nil, &APIError{Provider: b.name, Status: resp.StatusCode, Body: string(msg)}
	}
	return resp.Body, nil
}

func (b httpBase) postJSON(ctx context.Context, url string, headers map[string]string, body, into any) error {
	rc, err := b.post(ctx, url, headers, body)
	if err != nil {
		return err
	}
	defer rc.Close()
	if err := json.NewDecoder(io.LimitReader(rc, 32<<20)).Decode(into); err != nil {
		return fmt.Errorf("decode %s response: %w", b.name, err)
	}
	return nil
}

// postSSE calls fn with the data of each server-sent event.
func (b httpBase) postSSE(ctx context.Context, url string, headers map[string]string, body any, fn func([]byte) error) error {
	rc, err := b.post(ctx, url, headers, body)
	if err != nil {
		return err
	}
	defer rc.Close()
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		data, ok := bytes.CutPrefix(sc.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		data = bytes.TrimSpace(data)
		if len(data) == 0 || string(data) == "[DONE]" {
			continue
		}
		if err := fn(data); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read %s stream: %w", b.name, err)
	}
	return nil
}

var (
	errTruncated  = errors.New("the model stopped before finishing its reply")
	errEmptyReply = errors.New("the model returned an empty reply")
)

// ---- OpenAI ----

type openAI struct {
	httpBase
	url string
}

type openAIReply struct {
	Choices []struct {
		Message      struct{ Content string } `json:"message"`
		Delta        struct{ Content string } `json:"delta"`
		FinishReason string                   `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		In  int `json:"prompt_tokens"`
		Out int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct{ Message string } `json:"error"`
}

func (p *openAI) body(req ChatRequest, stream bool) map[string]any {
	msgs := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, map[string]string{"role": m.Role, "content": m.Content})
	}
	b := map[string]any{"model": p.model(req.Tier), "messages": msgs, "max_completion_tokens": maxTokens(req)}
	if t := p.temp(req); t != nil {
		b["temperature"] = *t
	}
	if req.JSON {
		b["response_format"] = map[string]string{"type": "json_object"}
	}
	if stream {
		b["stream"] = true
		b["stream_options"] = map[string]bool{"include_usage": true}
	}
	return b
}

func (p *openAI) headers() map[string]string {
	return map[string]string{"Authorization": "Bearer " + p.key}
}

func (p *openAI) Generate(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	var r openAIReply
	out := ChatResponse{Usage: Usage{Provider: p.name, Model: p.model(req.Tier)}}
	if err := p.postJSON(ctx, p.url+"/chat/completions", p.headers(), p.body(req, false), &r); err != nil {
		return out, err
	}
	if r.Usage != nil {
		out.Usage.InputTokens, out.Usage.OutputTokens = r.Usage.In, r.Usage.Out
	}
	if len(r.Choices) == 0 || r.Choices[0].Message.Content == "" {
		return out, errEmptyReply
	}
	if r.Choices[0].FinishReason == "length" {
		return out, errTruncated
	}
	out.Text = r.Choices[0].Message.Content
	return out, nil
}

func (p *openAI) Stream(ctx context.Context, req ChatRequest, onToken func(string) error) (Usage, error) {
	u := Usage{Provider: p.name, Model: p.model(req.Tier)}
	finish := ""
	err := p.postSSE(ctx, p.url+"/chat/completions", p.headers(), p.body(req, true), func(data []byte) error {
		var r openAIReply
		if err := json.Unmarshal(data, &r); err != nil {
			return fmt.Errorf("decode stream: %w", err)
		}
		if r.Error != nil {
			return &APIError{p.name, 500, r.Error.Message}
		}
		if r.Usage != nil {
			u.InputTokens, u.OutputTokens = r.Usage.In, r.Usage.Out
		}
		if len(r.Choices) == 0 {
			return nil
		}
		if f := r.Choices[0].FinishReason; f != "" {
			finish = f
		}
		return onToken(r.Choices[0].Delta.Content)
	})
	return u, streamEnd(err, finish, "stop")
}

func streamEnd(err error, finish, want string) error {
	if err != nil {
		return err
	}
	if finish != want {
		return errTruncated
	}
	return nil
}

type openAIEmbedder struct {
	httpBase
	model string
	url   string
}

func (p *openAIEmbedder) Model() string { return p.model }

func (p *openAIEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	var r struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := p.postJSON(ctx, p.url+"/embeddings", map[string]string{"Authorization": "Bearer " + p.key},
		map[string]any{"model": p.model, "input": texts, "dimensions": config.EmbeddingDims}, &r); err != nil {
		return nil, err
	}
	out := make([][]float32, len(texts))
	for _, d := range r.Data {
		if d.Index >= 0 && d.Index < len(out) {
			out[d.Index] = d.Embedding
		}
	}
	return out, nil
}

// ---- Gemini ----

type gemini struct {
	httpBase
	url string
}

type geminiReply struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text    string `json:"text"`
				Thought bool   `json:"thought"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	Usage struct {
		In       int `json:"promptTokenCount"`
		Out      int `json:"candidatesTokenCount"`
		Thoughts int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
}

func (r geminiReply) text() (string, string) {
	if len(r.Candidates) == 0 {
		return "", ""
	}
	var sb strings.Builder
	for _, part := range r.Candidates[0].Content.Parts {
		if !part.Thought {
			sb.WriteString(part.Text)
		}
	}
	return sb.String(), r.Candidates[0].FinishReason
}

func (p *gemini) body(req ChatRequest) map[string]any {
	var contents []map[string]any
	for _, m := range req.Messages {
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, map[string]any{"role": role, "parts": []map[string]string{{"text": m.Content}}})
	}
	gen := map[string]any{"maxOutputTokens": maxTokens(req)}
	if t := p.temp(req); t != nil {
		gen["temperature"] = *t
	}
	if req.JSON {
		gen["responseMimeType"] = "application/json"
	}
	return map[string]any{"contents": contents, "generationConfig": gen}
}

func (p *gemini) headers() map[string]string { return map[string]string{"x-goog-api-key": p.key} }

func (p *gemini) Generate(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	var r geminiReply
	model := p.model(req.Tier)
	out := ChatResponse{Usage: Usage{Provider: p.name, Model: model}}
	if err := p.postJSON(ctx, p.url+"/models/"+model+":generateContent", p.headers(), p.body(req), &r); err != nil {
		return out, err
	}
	out.Usage.InputTokens, out.Usage.OutputTokens = r.Usage.In, r.Usage.Out+r.Usage.Thoughts
	text, finish := r.text()
	if text == "" {
		return out, errEmptyReply
	}
	if finish == "MAX_TOKENS" {
		return out, errTruncated
	}
	out.Text = text
	return out, nil
}

func (p *gemini) Stream(ctx context.Context, req ChatRequest, onToken func(string) error) (Usage, error) {
	model := p.model(req.Tier)
	u := Usage{Provider: p.name, Model: model}
	finish := ""
	err := p.postSSE(ctx, p.url+"/models/"+model+":streamGenerateContent?alt=sse", p.headers(), p.body(req), func(data []byte) error {
		var r geminiReply
		if err := json.Unmarshal(data, &r); err != nil {
			return fmt.Errorf("decode stream: %w", err)
		}
		if r.Usage.In > 0 {
			u.InputTokens, u.OutputTokens = r.Usage.In, r.Usage.Out+r.Usage.Thoughts
		}
		text, f := r.text()
		if f != "" {
			finish = f
		}
		return onToken(text)
	})
	return u, streamEnd(err, finish, "STOP")
}

type geminiEmbedder struct {
	httpBase
	model string
	url   string
}

func (p *geminiEmbedder) Model() string { return p.model }

func (p *geminiEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	reqs := make([]map[string]any, 0, len(texts))
	for _, t := range texts {
		reqs = append(reqs, map[string]any{"model": "models/" + p.model, "outputDimensionality": config.EmbeddingDims,
			"content": map[string]any{"parts": []map[string]string{{"text": t}}}})
	}
	var r struct {
		Embeddings []struct{ Values []float32 } `json:"embeddings"`
	}
	if err := p.postJSON(ctx, p.url+"/models/"+p.model+":batchEmbedContents", map[string]string{"x-goog-api-key": p.key},
		map[string]any{"requests": reqs}, &r); err != nil {
		return nil, err
	}
	out := make([][]float32, 0, len(texts))
	for _, e := range r.Embeddings {
		out = append(out, e.Values)
	}
	return out, nil
}

// ---- Anthropic ----

type anthropic struct {
	httpBase
	url string
}

type anthropicUsage struct {
	In  int `json:"input_tokens"`
	Out int `json:"output_tokens"`
}

func (p *anthropic) body(req ChatRequest, stream bool) map[string]any {
	msgs := make([]map[string]string, 0, len(req.Messages))
	for _, m := range req.Messages {
		msgs = append(msgs, map[string]string{"role": m.Role, "content": m.Content})
	}
	b := map[string]any{"model": p.model(req.Tier), "messages": msgs, "max_tokens": maxTokens(req)}
	if t := p.temp(req); t != nil {
		b["temperature"] = *t
	}
	if stream {
		b["stream"] = true
	}
	return b
}

func (p *anthropic) headers() map[string]string {
	return map[string]string{"x-api-key": p.key, "anthropic-version": "2023-06-01"}
}

func (p *anthropic) Generate(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	var r struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string         `json:"stop_reason"`
		Usage      anthropicUsage `json:"usage"`
	}
	out := ChatResponse{Usage: Usage{Provider: p.name, Model: p.model(req.Tier)}}
	if err := p.postJSON(ctx, p.url+"/messages", p.headers(), p.body(req, false), &r); err != nil {
		return out, err
	}
	out.Usage.InputTokens, out.Usage.OutputTokens = r.Usage.In, r.Usage.Out
	var sb strings.Builder
	for _, c := range r.Content {
		if c.Type == "text" {
			sb.WriteString(c.Text)
		}
	}
	if sb.Len() == 0 {
		return out, errEmptyReply
	}
	if r.StopReason != "end_turn" {
		return out, errTruncated
	}
	out.Text = sb.String()
	return out, nil
}

func (p *anthropic) Stream(ctx context.Context, req ChatRequest, onToken func(string) error) (Usage, error) {
	u := Usage{Provider: p.name, Model: p.model(req.Tier)}
	finish := ""
	err := p.postSSE(ctx, p.url+"/messages", p.headers(), p.body(req, true), func(data []byte) error {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				Usage anthropicUsage `json:"usage"`
			} `json:"message"`
			Delta struct {
				Type       string `json:"type"`
				Text       string `json:"text"`
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Usage anthropicUsage           `json:"usage"`
			Error struct{ Message string } `json:"error"`
		}
		if err := json.Unmarshal(data, &e); err != nil {
			return fmt.Errorf("decode stream: %w", err)
		}
		switch e.Type {
		case "message_start":
			u.InputTokens = e.Message.Usage.In
		case "content_block_delta":
			if e.Delta.Type == "text_delta" {
				return onToken(e.Delta.Text)
			}
		case "message_delta":
			u.OutputTokens = e.Usage.Out
			finish = e.Delta.StopReason
		case "error":
			return &APIError{p.name, 529, e.Error.Message}
		}
		return nil
	})
	return u, streamEnd(err, finish, "end_turn")
}
