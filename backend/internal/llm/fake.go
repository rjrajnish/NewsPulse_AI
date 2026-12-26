package llm

import (
	"context"
	"encoding/json"
	"hash/fnv"
	"regexp"
	"strings"
	"unicode"

	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
)

// Fake is a deterministic provider for tests and for running the app without API keys.
// It copies text from the prompt's sources, so its output says nothing about real model quality.
type Fake struct {
	ID string // Defaults to "fake".
	// Reply overrides the built-in behaviour in tests.
	Reply func(req ChatRequest) (string, error)
}

func (f *Fake) Name() string {
	if f.ID == "" {
		return "fake"
	}
	return f.ID
}

func (f *Fake) Generate(_ context.Context, req ChatRequest) (ChatResponse, error) {
	reply := fakeReply
	if f.Reply != nil {
		reply = f.Reply
	}
	text, err := reply(req)
	if err != nil {
		return ChatResponse{}, err
	}
	in := 0
	for _, m := range req.Messages {
		in += EstimateTokens(m.Content)
	}
	return ChatResponse{Text: text, Usage: Usage{Provider: f.Name(), Model: "fake", InputTokens: in, OutputTokens: EstimateTokens(text)}}, nil
}

func (f *Fake) Stream(ctx context.Context, req ChatRequest, onToken func(string) error) (Usage, error) {
	r, err := f.Generate(ctx, req)
	if err != nil {
		return Usage{}, err
	}
	for _, tok := range strings.SplitAfter(r.Text, " ") {
		if err := ctx.Err(); err != nil {
			return Usage{Provider: f.Name(), Model: "fake"}, err
		}
		if err := onToken(tok); err != nil {
			return Usage{Provider: f.Name(), Model: "fake"}, err
		}
	}
	return r.Usage, nil
}

var fakeSource = regexp.MustCompile(`(?m)^\[(\d+)\] (.+?) \| .*\n(.+)`)

func fakeReply(req ChatRequest) (string, error) {
	prompt := req.Messages[len(req.Messages)-1].Content
	src := fakeSource.FindAllStringSubmatch(prompt, -1)
	sentence := func(i int) string {
		s, _, _ := strings.Cut(src[i][3], ". ")
		return strings.TrimSuffix(s, ".") + "."
	}
	encode := func(v any) (string, error) {
		b, err := json.Marshal(v)
		return string(b), err
	}
	switch req.Feature {
	case FeatureRewrite:
		_, q, _ := strings.Cut(prompt, "Latest question:")
		return encode(map[string]string{"question": strings.TrimSpace(q)})
	case FeatureClaims:
		_, text, _ := strings.Cut(prompt, "<draft>")
		text, _, _ = strings.Cut(text, "</draft>")
		claims := []string{}
		for _, line := range strings.Split(text, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				claims = append(claims, line)
			}
		}
		return encode(map[string]any{"claims": claims})
	case FeatureClaimCheck:
		if len(src) == 0 {
			return encode(map[string]any{"verdict": "not_found", "explanation": "No sources.", "source_ids": []int{}})
		}
		return encode(map[string]any{"verdict": "supported", "explanation": "Demo provider: not a real check.", "source_ids": []int{1}})
	case FeatureDraft:
		if len(src) == 0 {
			return "{}", nil
		}
		brief := []map[string]any{}
		for i := range min(3, len(src)) {
			brief = append(brief, map[string]any{"text": sentence(i), "citations": []int{i + 1}})
		}
		title := src[0][2]
		return encode(map[string]any{"headlines": []string{title, "Update: " + title, "Explained: " + title}, "brief": brief,
			"meta_title": truncate(title, 60), "meta_description": truncate(sentence(0), 150), "keywords": []string{"news"}})
	}
	if len(src) == 0 {
		return "There is not enough information in the sources.", nil
	}
	return "Demo answer: " + sentence(0) + " [1]", nil
}

func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// FakeEmbedder hashes words into a vector, so texts that share words are similar.
type FakeEmbedder struct{}

func (FakeEmbedder) Model() string { return "fake-embed" }

func (FakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, 0, len(texts))
	for _, t := range texts {
		v := make([]float32, config.EmbeddingDims)
		for _, w := range strings.FieldsFunc(strings.ToLower(t), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
		}) {
			if len(w) < 4 {
				continue // Skips most English function words.
			}
			h := fnv.New32a()
			_, _ = h.Write([]byte(w))
			v[h.Sum32()%config.EmbeddingDims]++
		}
		if !Normalize(v) {
			v[0] = 1
		}
		out = append(out, v)
	}
	return out, nil
}
