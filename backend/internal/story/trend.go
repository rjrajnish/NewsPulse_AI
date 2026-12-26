package story

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/realtime"
)

const minAlertSources = 3

// Score compares the last hour with the daily average and rewards coverage by many sources.
func Score(lastHour, lastDay, uniqueSources int) float64 {
	return (float64(lastHour) + 1) / (float64(lastDay)/24 + 1) * math.Log(1+float64(uniqueSources))
}

// Event is the WebSocket message for one alert.
type Event struct {
	Type string    `json:"type"`
	ID   int64     `json:"id"`
	Data EventData `json:"data"`
}

type EventData struct {
	StoryID int64   `json:"story_id"`
	Title   string  `json:"title"`
	Score   float32 `json:"score"`
}

type TrendEngine struct {
	Repo      *Repository
	Redis     *redis.Client
	Threshold float64
}

func (t *TrendEngine) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		if err := t.Tick(ctx); err != nil && ctx.Err() == nil {
			slog.Error("trend tick", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Tick rescores active stories and raises alerts. Several workers can run it at once.
func (t *TrendEngine) Tick(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 50*time.Second)
	defer cancel()
	rows, err := t.Repo.TrendCounts(ctx)
	if err != nil {
		return fmt.Errorf("count articles: %w", err)
	}
	ids, scores := make([]int64, len(rows)), make([]float32, len(rows))
	for i, r := range rows {
		ids[i], scores[i] = r.ID, float32(Score(int(r.LastHour), int(r.LastDay), int(r.UniqueSources)))
	}
	if err := t.Repo.SetTrendScores(ctx, db.SetTrendScoresParams{Ids: ids, Scores: scores}); err != nil {
		return fmt.Errorf("save scores: %w", err)
	}
	if err := t.Repo.ClearStaleTrends(ctx, ids); err != nil {
		return fmt.Errorf("clear old scores: %w", err)
	}
	for i, r := range rows {
		if float64(scores[i]) <= t.Threshold || r.UniqueSources < minAlertSources {
			continue
		}
		alert, raised, err := t.Repo.RaiseAlert(ctx, r.ID, float64(scores[i]))
		if err != nil {
			return err
		}
		if !raised {
			continue
		}
		msg, err := json.Marshal(Event{"trend.alert", alert.ID, EventData{r.ID, r.Title, alert.Score}})
		if err != nil {
			return fmt.Errorf("encode alert: %w", err)
		}
		slog.Info("trend alert", "story_id", r.ID, "score", alert.Score)
		if err := t.Redis.Publish(ctx, realtime.Channel, msg).Err(); err != nil {
			slog.Warn("publish alert, clients will catch up later", "alert_id", alert.ID, "error", err)
		}
	}
	return nil
}
