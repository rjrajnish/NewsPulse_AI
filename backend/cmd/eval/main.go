// Command eval measures clustering, retrieval, citations and refusals on the labelled corpus.
// It reads the articles that "seed -demo" added, so the worker must have indexed them first.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/rjrajnish/newspulse-ai/backend/evals"
	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/rag"
	"github.com/rjrajnish/newspulse-ai/backend/internal/story"
)

// Report is written as JSON, so scores can be compared after each change.
type Report struct {
	At               time.Time        `json:"at"`
	EmbeddingModel   string           `json:"embedding_model"`
	ChatProvider     string           `json:"chat_provider"`
	MinSimilarity    float64          `json:"min_similarity"`
	ClusterPairs     int              `json:"cluster_pairs"`
	Clustering       []ThresholdScore `json:"clustering"`
	RecallAt8        float64          `json:"recall_at_8"`
	CitationAccuracy *float64         `json:"citation_accuracy"` // Null when nothing was cited.
	CitationsJudged  int              `json:"citations_judged"`
	CorrectRefusal   float64          `json:"correct_refusal"`
	WrongRefusal     float64          `json:"wrong_refusal"`
	Failures         []string         `json:"failures"`
}

// ThresholdScore rates one CLUSTER_THRESHOLD on all article pairs.
type ThresholdScore struct {
	Threshold float64 `json:"threshold"`
	Precision float64 `json:"precision"`
	Recall    float64 `json:"recall"`
	F1        float64 `json:"f1"`
}

func main() {
	out := flag.String("out", "", "also write the report to this file")
	platform.SetupLogging("eval")
	flag.Parse()
	if err := run(*out); err != nil {
		slog.Error("eval failed", "error", err)
		os.Exit(1)
	}
}

func run(out string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	pool, err := platform.OpenPostgres(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	rdb, err := platform.OpenRedis(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()
	chat, emb := llm.New(cfg, llm.NewDBLedger(db.New(pool), cfg.Prices))
	repo := rag.NewRepository(pool)
	ret := rag.NewRetriever(repo, emb, rdb)
	svc := rag.NewService(repo, ret, chat, cfg.MinSimilarity)

	rep := Report{At: time.Now().UTC(), EmbeddingModel: emb.Model(), ChatProvider: cfg.Providers[0].Name, MinSimilarity: cfg.MinSimilarity}
	corpus, err := evals.Corpus()
	if err != nil {
		return err
	}
	if rep.Clustering, rep.ClusterPairs, err = clustering(ctx, emb, corpus); err != nil {
		return err
	}
	if err := questions(ctx, svc, chat, corpus, &rep); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return fmt.Errorf("encode report: %w", err)
	}
	fmt.Println(string(raw))
	if rep.EmbeddingModel == "fake-embed" || rep.ChatProvider == "fake" {
		fmt.Fprintln(os.Stderr, "note: a fake provider was used, so these scores only prove that the pipeline works")
	}
	if out != "" {
		if err := os.WriteFile(out, append(raw, '\n'), 0o644); err != nil {
			return fmt.Errorf("write report: %w", err)
		}
	}
	return nil
}

func clustering(ctx context.Context, emb llm.Embedder, corpus []evals.Article) ([]ThresholdScore, int, error) {
	vecs := make([][]float32, len(corpus))
	for i, a := range corpus {
		var texts []string
		for _, c := range rag.Split(a.Title + "\n\n" + a.Content) {
			texts = append(texts, rag.EmbedText(a.Title, time.Now(), c))
		}
		v, err := emb.Embed(ctx, texts)
		if err != nil {
			return nil, 0, fmt.Errorf("embed corpus: %w", err)
		}
		if vecs[i], err = story.Average(v); err != nil {
			return nil, 0, err
		}
	}
	var scores []ThresholdScore
	pairs := len(corpus) * (len(corpus) - 1) / 2
	for step := 20; step <= 95; step += 5 {
		t := float64(step) / 100
		var tp, fp, fn float64
		for i := range corpus {
			for j := range i {
				same, joined := corpus[i].Story == corpus[j].Story, llm.Cosine(vecs[i], vecs[j]) >= t
				switch {
				case same && joined:
					tp++
				case joined:
					fp++
				case same:
					fn++
				}
			}
		}
		s := ThresholdScore{Threshold: t, Precision: ratio(tp, tp+fp), Recall: ratio(tp, tp+fn)}
		s.F1 = ratio(2*s.Precision*s.Recall, s.Precision+s.Recall)
		scores = append(scores, s)
	}
	return scores, pairs, nil
}

type outcome struct {
	answer   rag.Answer
	found    bool
	judged   int
	correct  int
	question evals.Question
}

func questions(ctx context.Context, svc *rag.Service, chat llm.ChatProvider, corpus []evals.Article, rep *Report) error {
	qs, err := evals.Questions()
	if err != nil {
		return err
	}
	storyOf := map[string]string{}
	for _, a := range corpus {
		storyOf[a.URL()] = a.Story
	}
	results := make([]outcome, len(qs))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(4)
	for i, q := range qs {
		g.Go(func() error {
			a, err := svc.Answer(gctx, 0, q.Question, rag.Filters{}, func(string) error { return nil })
			if err != nil {
				return fmt.Errorf("answer %q: %w", q.Question, err)
			}
			o := outcome{answer: a, question: q}
			for _, c := range a.Chunks {
				o.found = o.found || (q.Answerable && storyOf[c.CanonicalUrl] == q.Story)
			}
			if o.judged, o.correct, err = judge(gctx, chat, a); err != nil {
				return err
			}
			results[i] = o
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}
	var answerable, unanswerable, found, refused, wrong, judged, correct float64
	for _, o := range results {
		judged, correct = judged+float64(o.judged), correct+float64(o.correct)
		if !o.question.Answerable {
			unanswerable++
			if o.answer.Refused {
				refused++
			} else {
				rep.Failures = append(rep.Failures, "answered but should refuse: "+o.question.Question)
			}
			continue
		}
		answerable++
		if o.found {
			found++
		} else {
			rep.Failures = append(rep.Failures, "right article not retrieved: "+o.question.Question)
		}
		if o.answer.Refused {
			wrong++
			rep.Failures = append(rep.Failures, "refused but should answer: "+o.question.Question)
		}
	}
	rep.RecallAt8, rep.CorrectRefusal, rep.WrongRefusal = ratio(found, answerable), ratio(refused, unanswerable), ratio(wrong, answerable)
	rep.CitationsJudged = int(judged)
	if judged > 0 {
		acc := correct / judged
		rep.CitationAccuracy = &acc
	}
	return nil
}

var (
	sentenceRE = regexp.MustCompile(`[^.!?।]+[.!?।]*(?:\s*\[\d+\][.]?)+`)
	markerRE   = regexp.MustCompile(`\[(\d+)\]`)
)

// judge asks the model whether each cited chunk supports its sentence.
func judge(ctx context.Context, chat llm.ChatProvider, a rag.Answer) (judged, correct int, err error) {
	for _, s := range sentenceRE.FindAllString(a.Text, -1) {
		claim := strings.TrimSpace(markerRE.ReplaceAllString(s, ""))
		for _, m := range markerRE.FindAllStringSubmatch(s, -1) {
			var n int
			if _, err := fmt.Sscan(m[1], &n); err != nil || n < 1 || n > len(a.Chunks) {
				continue
			}
			c := a.Chunks[n-1]
			prompt, err := rag.Render("claim_check_v1", map[string]any{"Claim": claim,
				"Sources": []rag.PromptSource{rag.NewPromptSource(1, c.Title, c.Publisher, c.PublishedAt, c.Content)}})
			if err != nil {
				return 0, 0, err
			}
			resp, err := chat.Generate(ctx, llm.ChatRequest{Feature: llm.FeatureClaimCheck, Tier: llm.Strong, JSON: true,
				Messages: []llm.Message{{Role: "user", Content: prompt}}})
			if err != nil {
				return 0, 0, fmt.Errorf("judge citation: %w", err)
			}
			var v struct {
				Verdict     string `json:"verdict"`
				Explanation string `json:"explanation"`
				SourceIDs   []int  `json:"source_ids"`
			}
			if err := llm.DecodeJSON(resp.Text, &v); err != nil {
				return 0, 0, fmt.Errorf("judge citation: %w", err)
			}
			judged++
			if v.Verdict == "supported" {
				correct++
			}
		}
	}
	return judged, correct, nil
}

func ratio(a, b float64) float64 {
	if b == 0 {
		return 0
	}
	return a / b
}
