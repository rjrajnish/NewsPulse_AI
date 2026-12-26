package story

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

type Service struct {
	repo *Repository
	rdb  *redis.Client
}

func NewService(repo *Repository, rdb *redis.Client) *Service { return &Service{repo, rdb} }

type cursor struct {
	ID    int64     `json:"id"`
	Score float32   `json:"score,omitempty"`
	Seen  time.Time `json:"seen,omitzero"`
}

// Page is one page of stories.
type Page struct {
	Data       []db.ListStoriesRow `json:"data"`
	NextCursor *string             `json:"next_cursor"`
}

// List returns a page, cached for 30 s.
func (s *Service) List(ctx context.Context, sort, language, cur string, limit int32) (Page, error) {
	if sort != "trending" && sort != "latest" {
		return Page{}, httpapi.BadRequest("The sort must be trending or latest.")
	}
	p := db.ListStoriesParams{Sort: sort, Language: language, MaxRows: limit + 1}
	if cur != "" {
		var c cursor
		if err := httpapi.DecodeCursor(cur, &c); err != nil {
			return Page{}, err
		}
		p.AfterID, p.AfterScore, p.AfterSeen = &c.ID, c.Score, c.Seen
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%s|%s|%d", sort, language, cur, limit))
	key := "cache:stories:" + hex.EncodeToString(sum[:])
	var page Page
	if raw, err := s.rdb.Get(ctx, key).Bytes(); err == nil && json.Unmarshal(raw, &page) == nil {
		return page, nil
	}
	rows, err := s.repo.ListStories(ctx, p)
	if err != nil {
		return Page{}, fmt.Errorf("list stories: %w", err)
	}
	page = Page{Data: rows}
	if len(rows) > int(limit) {
		page.Data = rows[:limit]
		last := page.Data[limit-1]
		c := cursor{ID: last.ID, Score: last.TrendScore, Seen: last.LastSeenAt}
		next := httpapi.EncodeCursor(c)
		page.NextCursor = &next
	}
	if raw, err := json.Marshal(page); err == nil {
		if err := s.rdb.Set(ctx, key, raw, 30*time.Second).Err(); err != nil {
			slog.Warn("cache stories", "error", err)
		}
	}
	return page, nil
}

// Detail is a story with its articles.
type Detail struct {
	db.GetStoryRow
	Articles []db.ListStoryArticlesRow `json:"articles"`
}

func (s *Service) Get(ctx context.Context, id int64) (Detail, error) {
	st, err := s.repo.GetStory(ctx, id)
	if err != nil {
		return Detail{}, err
	}
	arts, err := s.repo.ListStoryArticles(ctx, &id)
	if err != nil {
		return Detail{}, fmt.Errorf("list articles: %w", err)
	}
	return Detail{st, arts}, nil
}

// Alerts returns alerts newer than afterID in ascending order, or the most recent ones if it is nil.
func (s *Service) Alerts(ctx context.Context, afterID *int64) ([]db.ListAlertsAfterRow, error) {
	if afterID != nil {
		return s.repo.ListAlertsAfter(ctx, *afterID)
	}
	rows, err := s.repo.ListRecentAlerts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list alerts: %w", err)
	}
	out := make([]db.ListAlertsAfterRow, len(rows))
	for i, r := range rows {
		out[len(rows)-1-i] = db.ListAlertsAfterRow(r)
	}
	return out, nil
}
