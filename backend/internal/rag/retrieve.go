package rag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/pgvector/pgvector-go"
	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

// Filters narrow a search. Zero values mean no limit.
type Filters struct {
	From, To  time.Time
	Language  string
	SourceIDs []int64
}

// Chunk is one retrieved piece of evidence.
type Chunk = db.HybridSearchRow

// Result is a ranked list. Degraded means embeddings were down and only keywords were used.
type Result struct {
	Chunks        []Chunk
	TopSimilarity float64
	Degraded      bool
}

type Retriever struct {
	repo *Repository
	emb  llm.Embedder
	rdb  *redis.Client
}

func NewRetriever(repo *Repository, emb llm.Embedder, rdb *redis.Client) *Retriever {
	return &Retriever{repo, emb, rdb}
}

// Search returns up to limit chunks with at most perArticle from each article.
func (r *Retriever) Search(ctx context.Context, query string, f Filters, limit, perArticle int) (Result, error) {
	var res Result
	vec, err := r.embedQuery(ctx, query)
	if errors.Is(err, llm.ErrUnavailable) {
		slog.Warn("embedding unavailable, using keyword search only", "error", err)
		res.Degraded = true
		vec = make([]float32, config.EmbeddingDims)
	} else if err != nil {
		return res, err
	}
	if f.To.IsZero() {
		f.To = time.Now().AddDate(1, 0, 0)
	}
	if f.SourceIDs == nil {
		f.SourceIDs = []int64{}
	}
	rows, err := r.repo.Search(ctx, db.HybridSearchParams{Vec: pgvector.NewVector(vec), UseVector: !res.Degraded,
		FromDate: f.From, ToDate: f.To, Language: f.Language, SourceIds: f.SourceIDs, Keywords: Keywords(query),
		MaxRows: int32(max(24, limit*3))})
	if err != nil {
		return res, err
	}
	perArt := map[int64]int{}
	for _, c := range rows {
		res.TopSimilarity = max(res.TopSimilarity, c.Similarity)
		if perArt[c.ArticleID] >= perArticle || len(res.Chunks) >= limit {
			continue
		}
		perArt[c.ArticleID]++
		res.Chunks = append(res.Chunks, c)
	}
	return res, nil
}

func (r *Retriever) embedQuery(ctx context.Context, q string) ([]float32, error) {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(q))))
	key := fmt.Sprintf("cache:embed:%s:%s", r.emb.Model(), hex.EncodeToString(sum[:]))
	if raw, err := r.rdb.Get(ctx, key).Bytes(); err == nil {
		var v []float32
		if json.Unmarshal(raw, &v) == nil && len(v) == config.EmbeddingDims {
			return v, nil
		}
	}
	vecs, err := r.emb.Embed(ctx, []string{q})
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	if raw, err := json.Marshal(vecs[0]); err == nil {
		if err := r.rdb.Set(ctx, key, raw, 24*time.Hour).Err(); err != nil {
			slog.Warn("cache query embedding", "error", err)
		}
	}
	return vecs[0], nil
}
