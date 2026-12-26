// Package article stores articles and announces new ones.
package article

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

type Repository struct{ *db.Queries }

func NewRepository(q *db.Queries) *Repository { return &Repository{q} }

// Insert stores a pending article. It reports false if the URL or text is already known.
func (r *Repository) Insert(ctx context.Context, p db.InsertArticleParams) (int64, bool, error) {
	id, err := r.InsertArticle(ctx, p)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("insert article: %w", err)
	}
	return id, true, nil
}

// Stuck lists articles that have been pending for longer than age.
func (r *Repository) Stuck(ctx context.Context, age time.Duration, limit int32) ([]int64, error) {
	return r.ListStuckArticles(ctx, db.ListStuckArticlesParams{AgeSeconds: age.Seconds(), MaxRows: limit})
}
