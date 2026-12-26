package draft

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

type Repository struct {
	*db.Queries
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{db.New(pool), pool} }

// Save adds a new version. The lock keeps two editors from taking the same number.
func (r *Repository) Save(ctx context.Context, userID, storyID int64, language string, body Body, promptVersion string) (db.Draft, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return db.Draft{}, fmt.Errorf("encode draft: %w", err)
	}
	var d db.Draft
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.WithTx(tx)
		if err := q.LockDraftVersions(ctx, storyID); err != nil {
			return err
		}
		var err error
		d, err = q.InsertDraft(ctx, db.InsertDraftParams{StoryID: storyID, CreatedBy: userID, Language: language, Body: raw, PromptVersion: promptVersion})
		return err
	})
	if err != nil {
		return d, fmt.Errorf("save draft: %w", err)
	}
	return d, nil
}
