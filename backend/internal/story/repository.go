// Package story groups articles into stories and detects trends.
package story

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pgvector/pgvector-go"

	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

type Repository struct {
	*db.Queries
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{db.New(pool), pool} }

// Index replaces an article's chunks and assigns it to a story, all in one transaction.
func (r *Repository) Index(ctx context.Context, articleID int64, chunks []string, vecs [][]float32, model string, threshold float64) error {
	center, err := Average(vecs)
	if err != nil {
		return err
	}
	rows := make([]db.InsertChunksParams, len(chunks))
	for i, c := range chunks {
		rows[i] = db.InsertChunksParams{ArticleID: articleID, Position: int32(i), Content: c,
			Embedding: pgvector.NewVector(vecs[i]), EmbeddingModel: model}
	}
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.WithTx(tx)
		a, err := q.LockArticle(ctx, articleID)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && a.Status != "pending") {
			return nil // Another worker finished it first.
		}
		if err != nil {
			return err
		}
		if err := q.DeleteChunks(ctx, articleID); err != nil {
			return err
		}
		if _, err := q.InsertChunks(ctx, rows); err != nil {
			return err
		}
		// Taken last, so the lock that serializes all workers is held only briefly.
		if err := q.LockClustering(ctx); err != nil {
			return err
		}
		storyID, err := assign(ctx, q, a.Title, center, threshold)
		if err != nil {
			return err
		}
		return q.SetArticleReady(ctx, db.SetArticleReadyParams{ID: articleID, StoryID: &storyID})
	})
	if err != nil {
		return fmt.Errorf("index article %d: %w", articleID, err)
	}
	return nil
}

func assign(ctx context.Context, q *db.Queries, title string, vec []float32, threshold float64) (int64, error) {
	near, err := q.NearestStory(ctx, pgvector.NewVector(vec))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	if err == nil && near.Similarity >= threshold {
		centroid := MoveCentroid(near.Centroid.Slice(), vec, int(near.ArticleCount))
		return near.ID, q.JoinStory(ctx, db.JoinStoryParams{ID: near.ID, Centroid: pgvector.NewVector(centroid)})
	}
	return q.CreateStory(ctx, db.CreateStoryParams{Title: title, Centroid: pgvector.NewVector(vec)})
}

// RaiseAlert stores an alert unless the story already had one in the past hour.
func (r *Repository) RaiseAlert(ctx context.Context, storyID int64, score float64) (db.Alert, bool, error) {
	var alert db.Alert
	raised := false
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.WithTx(tx)
		n, err := q.ClaimAlert(ctx, storyID)
		if err != nil || n == 0 {
			return err
		}
		raised = true
		alert, err = q.InsertAlert(ctx, db.InsertAlertParams{StoryID: storyID, Score: float32(score)})
		return err
	})
	if err != nil {
		return alert, false, fmt.Errorf("raise alert: %w", err)
	}
	return alert, raised, nil
}

// Average returns the normalized mean of unit vectors.
func Average(vecs [][]float32) ([]float32, error) {
	if len(vecs) == 0 {
		return nil, errors.New("no vectors to average")
	}
	sum := make([]float32, len(vecs[0]))
	for _, v := range vecs {
		for i, x := range v {
			sum[i] += x
		}
	}
	if !llm.Normalize(sum) {
		return nil, errors.New("the vectors cancel out")
	}
	return sum, nil
}

// MoveCentroid applies (old*n + new) / (n+1) and normalizes. The division does not change the direction.
func MoveCentroid(old, vec []float32, n int) []float32 {
	out := make([]float32, len(old))
	for i := range old {
		out[i] = old[i]*float32(n) + vec[i]
	}
	if !llm.Normalize(out) {
		return old
	}
	return out
}
