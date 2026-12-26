package rag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

const (
	answerPrompt  = "answer_v1"
	answerSources = 8
	perArticle    = 2
	Refusal       = "There is not enough information in the archive to answer this."
)

// Citation links an answer's [n] marker to an article.
type Citation struct {
	ID          int       `json:"id"`
	ArticleID   int64     `json:"article_id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	Publisher   string    `json:"publisher"`
	PublishedAt time.Time `json:"published_at"`
}

// Answer is a finished reply.
type Answer struct {
	Text                      string
	Citations                 []Citation
	Chunks                    []Chunk // What the model was shown, numbered from 1.
	Refused                   bool
	ConversationID, MessageID int64
}

type Service struct {
	repo          *Repository
	retriever     *Retriever
	chat          llm.ChatProvider
	minSimilarity float64
}

func NewService(repo *Repository, ret *Retriever, chat llm.ChatProvider, minSimilarity float64) *Service {
	return &Service{repo, ret, chat, minSimilarity}
}

type Question struct {
	UserID         int64
	ConversationID *int64
	Text           string
	Filters        Filters
}

// Ask answers in the context of a conversation and stores the exchange.
func (s *Service) Ask(ctx context.Context, q Question, onToken func(string) error) (Answer, error) {
	standalone := q.Text
	if q.ConversationID != nil {
		if _, err := s.repo.GetConversation(ctx, db.GetConversationParams{ID: *q.ConversationID, UserID: q.UserID}); errors.Is(err, pgx.ErrNoRows) {
			return Answer{}, httpapi.NotFound("The conversation")
		} else if err != nil {
			return Answer{}, fmt.Errorf("load conversation: %w", err)
		}
		var err error
		if standalone, err = s.rewrite(ctx, q); err != nil {
			return Answer{}, err
		}
	}
	a, err := s.Answer(ctx, q.UserID, standalone, q.Filters, onToken)
	if err != nil {
		return a, err
	}
	a.ConversationID, a.MessageID, err = s.repo.SaveExchange(ctx, q.UserID, q.ConversationID, q.Text, a.Text, a.Citations)
	return a, err
}

// Answer retrieves evidence and streams a cited answer without storing anything.
func (s *Service) Answer(ctx context.Context, userID int64, question string, f Filters, onToken func(string) error) (Answer, error) {
	start := time.Now()
	res, err := s.retriever.Search(ctx, question, f, answerSources, perArticle)
	if err != nil {
		return Answer{}, err
	}
	a := Answer{Chunks: res.Chunks, Citations: []Citation{}}
	// Similarity is unknown when embeddings are down, so then the prompt's own rule has to catch weak evidence.
	if len(res.Chunks) == 0 || (!res.Degraded && res.TopSimilarity < s.minSimilarity) {
		platform.Refusals.Inc()
		a.Text, a.Refused = Refusal, true
		return a, onToken(Refusal)
	}
	sources := make([]PromptSource, len(res.Chunks))
	for i, c := range res.Chunks {
		sources[i] = NewPromptSource(i+1, c.Title, c.Publisher, c.PublishedAt, c.Content)
	}
	lang := f.Language
	if lang == "" {
		lang = "the same language as the question"
	}
	prompt, err := Render(answerPrompt, map[string]any{"Language": lang, "Sources": sources, "Question": question})
	if err != nil {
		return a, err
	}
	filter := NewCitationFilter(len(sources))
	var text strings.Builder
	emit := func(t string) error {
		if t == "" {
			return nil
		}
		if text.Len() == 0 {
			platform.FirstToken.Observe(time.Since(start).Seconds())
		}
		text.WriteString(t)
		return onToken(t)
	}
	if _, err := s.chat.Stream(ctx, llm.ChatRequest{Feature: llm.FeatureAnswer, UserID: userID, Tier: llm.Strong, Temperature: 0.2,
		Messages: []llm.Message{{Role: "user", Content: prompt}}}, func(t string) error { return emit(filter.Push(t)) }); err != nil {
		return a, fmt.Errorf("stream answer: %w", err)
	}
	if err := emit(filter.Flush()); err != nil {
		return a, err
	}
	a.Text = text.String()
	for _, n := range filter.Used() {
		c := res.Chunks[n-1]
		a.Citations = append(a.Citations, Citation{n, c.ArticleID, c.Title, c.CanonicalUrl, c.Publisher, c.PublishedAt})
	}
	a.Refused = len(a.Citations) == 0 // The model found nothing it could cite.
	return a, nil
}

// rewrite makes a follow-up question stand alone. A failure falls back to the original text.
func (s *Service) rewrite(ctx context.Context, q Question) (string, error) {
	history, err := s.repo.RecentMessages(ctx, *q.ConversationID)
	if err != nil {
		return "", fmt.Errorf("load history: %w", err)
	}
	if len(history) == 0 {
		return q.Text, nil
	}
	slices.Reverse(history)
	for i := range history {
		history[i].Content = shorten(clean(history[i].Content), 1000)
	}
	prompt, err := Render("rewrite_v1", map[string]any{"History": history, "Question": q.Text})
	if err != nil {
		return "", err
	}
	resp, err := s.chat.Generate(ctx, llm.ChatRequest{Feature: llm.FeatureRewrite, UserID: q.UserID, Tier: llm.Fast, JSON: true,
		Messages: []llm.Message{{Role: "user", Content: prompt}}})
	if errors.Is(err, llm.ErrBudget) || ctx.Err() != nil {
		return "", err
	}
	var out struct {
		Question string `json:"question"`
	}
	if err == nil {
		err = llm.DecodeJSON(resp.Text, &out)
	}
	if err != nil || strings.TrimSpace(out.Question) == "" {
		slog.Warn("query rewrite failed, using the original question", "error", err)
		return q.Text, nil
	}
	return out.Question, nil
}

// Hit is one search result.
type Hit struct {
	ArticleID   int64     `json:"article_id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	Publisher   string    `json:"publisher"`
	SourceID    int64     `json:"source_id"`
	Language    string    `json:"language"`
	PublishedAt time.Time `json:"published_at"`
	Excerpt     string    `json:"excerpt"`
}

// Search returns one result per article.
func (s *Service) Search(ctx context.Context, q string, f Filters) ([]Hit, bool, error) {
	res, err := s.retriever.Search(ctx, q, f, 20, 1)
	if err != nil {
		return nil, false, err
	}
	hits := make([]Hit, 0, len(res.Chunks))
	for _, c := range res.Chunks {
		hits = append(hits, Hit{c.ArticleID, c.Title, c.CanonicalUrl, c.Publisher, c.SourceID, c.Language, c.PublishedAt,
			shorten(strings.TrimSpace(strings.TrimPrefix(c.Content, c.Title)), 300)})
	}
	return hits, res.Degraded, nil
}

func (s *Service) Conversations(ctx context.Context, userID int64) ([]db.ListConversationsRow, error) {
	return s.repo.ListConversations(ctx, userID)
}

// Message mirrors the API shape of a stored message.
type Message struct {
	ID        int64           `json:"id"`
	Role      string          `json:"role"`
	Content   string          `json:"content"`
	Citations json.RawMessage `json:"citations"`
	CreatedAt time.Time       `json:"created_at"`
}

func (s *Service) Messages(ctx context.Context, userID, convID int64) ([]Message, error) {
	if _, err := s.repo.GetConversation(ctx, db.GetConversationParams{ID: convID, UserID: userID}); err != nil {
		return nil, err
	}
	rows, err := s.repo.ListMessages(ctx, convID)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	out := make([]Message, 0, len(rows))
	for _, m := range rows {
		out = append(out, Message(m))
	}
	return out, nil
}
