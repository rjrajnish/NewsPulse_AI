package story

import (
	"context"
	"fmt"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/testutil"
)

func TestScore(t *testing.T) {
	if got, want := Score(5, 24, 3), 6.0/2.0*math.Log(4); math.Abs(got-want) > 1e-9 {
		t.Errorf("got %f, want %f", got, want)
	}
	if Score(0, 0, 0) != 0 {
		t.Error("an empty story should score 0")
	}
}

func TestMoveCentroid(t *testing.T) {
	got := MoveCentroid([]float32{1, 0}, []float32{0, 1}, 3) // (3,1) normalized
	if math.Abs(float64(got[0])-3/math.Sqrt(10)) > 1e-6 || math.Abs(float64(got[1])-1/math.Sqrt(10)) > 1e-6 {
		t.Errorf("got %v", got)
	}
}

// vec returns a unit vector that is mostly on one axis.
func vec(axis int, noise float32) []float32 {
	v := make([]float32, config.EmbeddingDims)
	v[axis], v[axis+1] = float32(math.Sqrt(float64(1-noise*noise))), noise
	return v
}

func TestConcurrentClusteringMakesOneStory(t *testing.T) {
	pool := testutil.DB(t)
	rdb, _ := testutil.Redis(t)
	ctx := context.Background()
	repo := NewRepository(pool)
	var sources []db.Source
	for i := range 3 {
		s, err := repo.CreateSource(ctx, db.CreateSourceParams{Name: fmt.Sprint(i), FeedUrl: fmt.Sprint("https://s.example/", i), Language: "en", PollSeconds: 120})
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, s)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		id, err := repo.InsertArticle(ctx, db.InsertArticleParams{SourceID: sources[i%3].ID, CanonicalUrl: fmt.Sprint("u", i), Title: "T",
			Content: "c", ContentHash: fmt.Sprint(i), Language: "en", PublishedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			for range 2 { // Repeating a message must be harmless.
				if err := repo.Index(ctx, id, []string{"c"}, [][]float32{vec(0, float32(i)/100)}, "m", 0.82); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	st, err := repo.ListStories(ctx, db.ListStoriesParams{Sort: "latest", MaxRows: 10})
	if err != nil || len(st) != 1 || st[0].ArticleCount != 12 || st[0].SourceCount != 3 {
		t.Fatalf("stories = %+v, %v", st, err)
	}

	// The trend job alerts once, even when several workers run it.
	sub := rdb.Subscribe(ctx, "alerts")
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		wg.Go(func() {
			if err := (&TrendEngine{Repo: repo, Redis: rdb, Threshold: 4}).Tick(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	alerts, err := repo.ListAlertsAfter(ctx, 0)
	if err != nil || len(alerts) != 1 {
		t.Fatalf("alerts = %+v, %v", alerts, err)
	}
	select {
	case <-sub.Channel():
	case <-time.After(5 * time.Second):
		t.Error("the alert was not published")
	}
}
