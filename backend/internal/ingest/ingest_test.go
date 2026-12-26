package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/internal/article"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/source"
	"github.com/rjrajnish/newspulse-ai/backend/internal/story"
	"github.com/rjrajnish/newspulse-ai/backend/internal/testutil"
)

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"HTTPS://News.Example:443/a/?utm_source=x&b=2&a=1#top": "https://news.example/a?a=1&b=2",
		"/story/5?fbclid=z": "https://feed.example/story/5",
		"https://x.example": "https://x.example/",
	} {
		if got, err := NormalizeURL(in, "https://feed.example/rss"); err != nil || got != want {
			t.Errorf("%s became %s (%v), want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "javascript:alert(1)", "mailto:a@b.c"} {
		if got, err := NormalizeURL(bad, "https://feed.example/rss"); err == nil {
			t.Errorf("%q was accepted as %s", bad, got)
		}
	}
}

func TestCleanHTML(t *testing.T) {
	got := CleanHTML(`<nav>Menu</nav><p>First &amp; <b>best</b>.</p><script>alert(1)</script><p>First &amp; best.</p><p>Second.</p><p>Read more</p>`)
	if got != "First & best.\n\nSecond." {
		t.Errorf("got %q", got)
	}
}

func TestContentHashAndLanguage(t *testing.T) {
	long := strings.Repeat("same text ", 40)
	if ContentHash("A", long) != ContentHash("B", strings.ToUpper(long)) {
		t.Error("the same long text should match under any title")
	}
	if ContentHash("A", "stub") == ContentHash("B", "stub") {
		t.Error("stubs with different titles should differ")
	}
	if detectLanguage("दिल्ली में बारिश", "en") != "hi" || detectLanguage("Rain in Delhi", "en") != "en" {
		t.Error("language detection")
	}
}

func TestPublicIP(t *testing.T) {
	for ip, want := range map[string]bool{"8.8.8.8": true, "2606:4700::1": true, "127.0.0.1": false, "10.1.2.3": false,
		"169.254.169.254": false, "192.168.0.1": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false, "fc00::1": false,
		"fe80::1": false, "::ffff:127.0.0.1": false, "64:ff9b::7f00:1": false, "224.0.0.1": false} {
		if got := publicIP(netip.MustParseAddr(ip)); got != want {
			t.Errorf("publicIP(%s) = %v", ip, got)
		}
	}
}

func TestFetcherBlocksPrivateAddresses(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	for _, u := range []string{srv.URL, strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)} {
		if _, err := NewFetcher().Fetch(context.Background(), db.Source{FeedUrl: u}); !errors.Is(err, errBlockedIP) {
			t.Errorf("%s: %v", u, err)
		}
	}
}

func TestFetcherLimits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			fmt.Fprint(w, "User-agent: *\nDisallow: /private")
		case "/big":
			fmt.Fprint(w, strings.Repeat("x", maxFeedBytes+1))
		}
	}))
	defer srv.Close()
	f := newFetcher(nil)
	if _, err := f.Fetch(context.Background(), db.Source{FeedUrl: srv.URL + "/private/rss"}); err == nil || !strings.Contains(err.Error(), "robots") {
		t.Errorf("robots.txt ignored: %v", err)
	}
	if _, err := f.Fetch(context.Background(), db.Source{FeedUrl: srv.URL + "/big"}); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("size limit ignored: %v", err)
	}
}

const feedXML = `<?xml version="1.0"?><rss version="2.0"><channel><title>T</title>
<item><title>Bridge closed in Port Velm</title><link>https://n.example/1?utm_source=rss</link><description>&lt;p&gt;Engineers closed the bridge after finding cracks in steel beams.&lt;/p&gt;</description></item>
<item><title>Bridge closed in Port Velm</title><link>https://n.example/1</link><description>Engineers closed the bridge after finding cracks in steel beams.</description></item>
<item><title>Cup final tonight</title><link>https://n.example/2</link><description>Rovers meet United at Kestrel Park tonight.</description></item>
<item><title>No link</title></item></channel></rss>`

type flakyEmbedder struct {
	llm.FakeEmbedder
	err error
}

func (f *flakyEmbedder) Embed(ctx context.Context, t []string) ([][]float32, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.FakeEmbedder.Embed(ctx, t)
}

// TestPipeline checks that repeated runs add no duplicates and a dead worker loses nothing.
func TestPipeline(t *testing.T) {
	pool := testutil.DB(t)
	rdb, _ := testutil.Redis(t)
	ctx := context.Background()
	q := db.New(pool)
	var hits, fail atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		hits.Add(1)
		if fail.Load() == 1 {
			http.Error(w, "down", 500)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		fmt.Fprint(w, feedXML)
	}))
	defer srv.Close()

	articles, sources := article.NewRepository(q), source.NewRepository(q)
	col := &Collector{Sources: sources, Articles: articles, Redis: rdb, Fetcher: newFetcher(nil), Workers: 1}
	emb := &flakyEmbedder{}
	idx := &Indexer{Articles: articles, Stories: story.NewRepository(pool), Embedder: emb, Redis: rdb, Threshold: 0.5, Name: "t"}
	if err := idx.EnsureGroup(ctx); err != nil {
		t.Fatal(err)
	}
	if err := idx.EnsureGroup(ctx); err != nil {
		t.Fatalf("second EnsureGroup: %v", err)
	}
	src, err := q.CreateSource(ctx, db.CreateSourceParams{Name: "N", FeedUrl: srv.URL + "/rss", Language: "en", PollSeconds: 120})
	if err != nil {
		t.Fatal(err)
	}
	count := func(sql string) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	due, err := sources.ClaimDueSources(ctx, 10)
	if err != nil || len(due) != 1 {
		t.Fatalf("due = %v, %v", due, err)
	}
	if again, _ := sources.ClaimDueSources(ctx, 10); len(again) != 0 {
		t.Fatal("a source was claimed twice")
	}

	// Two runs without validators re-read the whole feed, and must not add duplicates.
	for range 2 {
		if err := col.Collect(ctx, src); err != nil {
			t.Fatal(err)
		}
	}
	if n := count("SELECT count(*) FROM articles"); n != 2 {
		t.Fatalf("%d articles, want 2", n)
	}
	rows, _ := sources.ListSources(ctx)
	if err := col.Collect(ctx, rows[0]); err != nil { // Now with the saved ETag.
		t.Fatal(err)
	}

	// A worker takes the first message and dies. Another one must recover it.
	if err := rdb.XReadGroup(ctx, xread("dead-worker")).Err(); err != nil {
		t.Fatal(err)
	}
	if err := idx.ReadOnce(ctx, "alive", -1); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT count(*) FROM articles WHERE status='ready'"); n != 1 {
		t.Fatalf("%d ready, want 1", n)
	}
	if err := idx.Reclaim(ctx, "alive"); err != nil {
		t.Fatal(err)
	}
	if n := count("SELECT count(*) FROM articles WHERE status='ready' AND story_id IS NOT NULL"); n != 2 {
		t.Fatalf("%d ready after reclaim, want 2", n)
	}
	if p, _ := rdb.XPending(ctx, Stream, Group).Result(); p.Count != 0 {
		t.Errorf("%d messages were never acknowledged", p.Count)
	}

	insert := func(slug string) int64 {
		t.Helper()
		id, isNew, err := articles.Insert(ctx, NewArticle(src, "https://n.example/"+slug, slug, "Text about "+slug, time.Now()))
		if err != nil || !isNew {
			t.Fatal(isNew, err)
		}
		return id
	}
	status := func(id int64) string {
		t.Helper()
		a, err := articles.GetArticle(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Status
	}

	// Stored but never published, as after a crash: the sweeper requeues it once.
	lost := insert("lost")
	if _, err := pool.Exec(ctx, "UPDATE articles SET created_at = now() - interval '6 minutes' WHERE id=$1", lost); err != nil {
		t.Fatal(err)
	}
	sw := &Sweeper{Articles: articles, Redis: rdb}
	if n, err := sw.Sweep(ctx); n != 1 || err != nil {
		t.Fatalf("swept %d, %v", n, err)
	}
	if n, _ := sw.Sweep(ctx); n != 0 {
		t.Error("the sweeper queued the same article twice")
	}
	// During an outage the article stays pending instead of being buried.
	emb.err = llm.ErrUnavailable
	if err := idx.ReadOnce(ctx, "alive", -1); err != nil {
		t.Fatal(err)
	}
	if s := status(lost); s != "pending" {
		t.Fatalf("status during outage = %s", s)
	}

	// An article that always fails goes to the dead-letter stream after five attempts.
	emb.err = errors.New("bad input")
	poison := insert("poison")
	if err := Publish(ctx, rdb, poison); err != nil {
		t.Fatal(err)
	}
	if err := idx.ReadOnce(ctx, "alive", -1); err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= MaxAttempts; i++ {
		if s := status(poison); s != "pending" {
			t.Fatalf("status before attempt %d = %s", i, s)
		}
		if err := idx.Reclaim(ctx, "alive"); err != nil {
			t.Fatal(err)
		}
	}
	if n, _ := rdb.XLen(ctx, DeadStream).Result(); n != 1 || status(poison) != "failed" {
		t.Errorf("dead stream has %d, status %s", n, status(poison))
	}

	// Failures back off, and each one is counted.
	fail.Store(1)
	if err := col.Collect(ctx, src); err == nil {
		t.Error("a failing feed reported success")
	}
	rows, _ = sources.ListSources(ctx)
	if rows[0].FailureCount != 1 || time.Until(rows[0].NextFetchAt) < 3*time.Minute {
		t.Errorf("no backoff: %+v", rows[0])
	}
}
