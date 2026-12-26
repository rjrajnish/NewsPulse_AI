package rag

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

// Repository wraps queries/rag.sql with the transactions that need more than one statement.
type Repository struct {
	*db.Queries
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository { return &Repository{db.New(pool), pool} }

// Search runs the hybrid query. Iterative scan keeps strict filters from starving the HNSW index.
func (r *Repository) Search(ctx context.Context, p db.HybridSearchParams) ([]db.HybridSearchRow, error) {
	var rows []db.HybridSearchRow
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL hnsw.iterative_scan = 'strict_order'"); err != nil {
			return err
		}
		var err error
		rows, err = r.WithTx(tx).HybridSearch(ctx, p)
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("hybrid search: %w", err)
	}
	return rows, nil
}

// SaveExchange stores a question and its answer together, creating the conversation if needed.
func (r *Repository) SaveExchange(ctx context.Context, userID int64, convID *int64, question, answer string, cites []Citation) (int64, int64, error) {
	raw, err := json.Marshal(cites)
	if err != nil {
		return 0, 0, fmt.Errorf("encode citations: %w", err)
	}
	var conv, msg int64
	err = pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := r.WithTx(tx)
		if convID != nil {
			conv = *convID
		} else {
			var err error
			if conv, err = q.CreateConversation(ctx, db.CreateConversationParams{UserID: userID, Title: shorten(question, 80)}); err != nil {
				return err
			}
		}
		if _, err := q.InsertMessage(ctx, db.InsertMessageParams{ConversationID: conv, Role: "user", Content: question, Citations: json.RawMessage("[]")}); err != nil {
			return err
		}
		var err error
		msg, err = q.InsertMessage(ctx, db.InsertMessageParams{ConversationID: conv, Role: "assistant", Content: answer, Citations: raw})
		return err
	})
	if err != nil {
		return 0, 0, fmt.Errorf("save exchange: %w", err)
	}
	return conv, msg, nil
}

func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
