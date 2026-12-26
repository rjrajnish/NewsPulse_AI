package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/rjrajnish/newspulse-ai/backend/evals"
	"github.com/rjrajnish/newspulse-ai/backend/internal/article"
	"github.com/rjrajnish/newspulse-ai/backend/internal/auth"
	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/ingest"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/story"
	"github.com/rjrajnish/newspulse-ai/backend/internal/testutil"
)

const password = "correct horse battery"

type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	rdb  *redis.Client
	q    *db.Queries
	fake *llm.Fake
	cfg  config.Config
	srv  *httptest.Server
}

func setup(t *testing.T) *env {
	t.Helper()
	t.Parallel() // Every test has its own database and Redis.
	pool := testutil.DB(t)
	rdb, _ := testutil.Redis(t)
	e := &env{t: t, pool: pool, rdb: rdb, q: db.New(pool), fake: &llm.Fake{},
		cfg: config.Config{JWTSecret: strings.Repeat("s", 32), RateLimitPerMinute: 1000, MinSimilarity: 0.2}}
	for email, role := range map[string]string{"admin@x.test": "admin", "ed@x.test": "editor", "ed2@x.test": "editor"} {
		if _, err := e.q.UpsertUser(context.Background(), db.UpsertUserParams{Email: email, PasswordHash: auth.HashPassword(password), Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	e.srv = e.serve()
	return e
}

// serve starts one more API instance on the same database and Redis.
func (e *env) serve(providers ...llm.ChatProvider) *httptest.Server {
	e.t.Helper()
	if providers == nil {
		providers = []llm.ChatProvider{e.fake}
	}
	ledger := llm.NewDBLedger(e.q, nil)
	g, hub, err := NewAPI(e.cfg, e.pool, e.rdb, llm.NewRouter(ledger, providers...), llm.NewResilientEmbedder("fake", llm.FakeEmbedder{}, ledger))
	if err != nil {
		e.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go hub.Run(ctx)
	srv := httptest.NewServer(g.Root)
	e.t.Cleanup(func() { cancel(); srv.Close() })
	return srv
}

// loadCorpus indexes the demo articles and returns the ID of one story.
func (e *env) loadCorpus() int64 {
	e.t.Helper()
	ctx := context.Background()
	corpus, err := evals.Corpus()
	if err != nil {
		e.t.Fatal(err)
	}
	articles := article.NewRepository(e.q)
	idx := &ingest.Indexer{Articles: articles, Stories: story.NewRepository(e.pool), Embedder: llm.FakeEmbedder{}, Redis: e.rdb, Threshold: 0.3}
	for _, a := range corpus {
		src, err := e.q.EnsureSource(ctx, db.EnsureSourceParams{Name: a.Publisher, FeedUrl: "https://demo.example/" + a.Publisher, Language: "en"})
		if err != nil {
			e.t.Fatal(err)
		}
		id, _, err := articles.Insert(ctx, a.Row(src, time.Now().Add(-time.Minute)))
		if err == nil {
			err = idx.Index(ctx, id)
		}
		if err != nil {
			e.t.Fatal(err)
		}
	}
	var id int64
	if err := e.pool.QueryRow(ctx, "SELECT story_id FROM articles WHERE canonical_url = 'https://demo.example/bridge-1'").Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

type client struct {
	t     *testing.T
	base  string
	http  *http.Client
	token string
}

func (e *env) login(srv *httptest.Server, email string) *client {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{t: e.t, base: srv.URL, http: &http.Client{Jar: jar}}
	var s struct {
		AccessToken string `json:"access_token"`
	}
	if code := c.do("POST", "/auth/login", map[string]string{"email": email, "password": password}, &s); code != 200 {
		e.t.Fatalf("login returned %d", code)
	}
	c.token = s.AccessToken
	return c
}

func (c *client) raw(method, path string, body any) *http.Response {
	c.t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, c.base+"/api/v1"+path, bytes.NewReader(b))
	if body == nil {
		req.Body, req.ContentLength = http.NoBody, 0
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	c.t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func (c *client) do(method, path string, body, into any) int {
	c.t.Helper()
	resp := c.raw(method, path, body)
	raw, _ := io.ReadAll(resp.Body)
	if into != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, into); err != nil {
			c.t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
	return resp.StatusCode
}

type sseEvent struct{ name, data string }

func (c *client) ask(body map[string]any) (int, []sseEvent) {
	c.t.Helper()
	resp := c.raw("POST", "/ask", body)
	var out []sseEvent
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		if n, ok := strings.CutPrefix(sc.Text(), "event: "); ok {
			out = append(out, sseEvent{name: n})
		} else if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			out[len(out)-1].data = d
		}
	}
	return resp.StatusCode, out
}

func text(events []sseEvent) string {
	var sb strings.Builder
	for _, e := range events {
		if e.name == "token" {
			var d struct{ Text string }
			_ = json.Unmarshal([]byte(e.data), &d)
			sb.WriteString(d.Text)
		}
	}
	return sb.String()
}

// Phase 1: an admin can add a feed, and an editor gets 403 on admin routes.
func TestAuthAndRoles(t *testing.T) {
	e := setup(t)
	admin, ed := e.login(e.srv, "admin@x.test"), e.login(e.srv, "ed@x.test")
	feed := map[string]any{"name": "Wire", "feed_url": "https://wire.example/rss"}
	if code := admin.do("POST", "/admin/sources", feed, nil); code != 201 {
		t.Errorf("admin add = %d", code)
	}
	if code := admin.do("POST", "/admin/sources", feed, nil); code != 409 {
		t.Errorf("duplicate add = %d", code)
	}
	if code := admin.do("POST", "/admin/sources", map[string]any{"name": "x", "feed_url": "file:///etc/passwd"}, nil); code != 400 {
		t.Errorf("bad url = %d", code)
	}
	for _, p := range []string{"/admin/sources", "/admin/usage", "/admin/users"} {
		if code := ed.do("GET", p, nil, nil); code != 403 {
			t.Errorf("editor GET %s = %d", p, code)
		}
		if code := admin.do("GET", p, nil, nil); code != 200 {
			t.Errorf("admin GET %s = %d", p, code)
		}
	}
	anon := &client{t: t, base: e.srv.URL, http: http.DefaultClient}
	if code := anon.do("GET", "/stories", nil, nil); code != 401 {
		t.Errorf("anonymous = %d", code)
	}
	if code := anon.do("POST", "/auth/login", map[string]string{"email": "ed@x.test", "password": "wrong"}, nil); code != 401 {
		t.Errorf("wrong password = %d", code)
	}

	// Refresh rotates the cookie. Reusing an old one later ends every session.
	cookies := func() []*http.Cookie {
		u, _ := url.Parse(e.srv.URL + "/api/v1/auth")
		return ed.http.Jar.Cookies(u)
	}
	old := cookies()[0].Value
	if code := ed.do("POST", "/auth/refresh", nil, nil); code != 200 {
		t.Fatalf("refresh = %d", code)
	}
	if cookies()[0].Value == old {
		t.Error("the refresh token was not rotated")
	}
	if _, err := e.pool.Exec(context.Background(), "UPDATE refresh_tokens SET revoked_at = now() - interval '1 hour' WHERE revoked_at IS NOT NULL"); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", e.srv.URL+"/api/v1/auth/refresh", nil)
	req.AddCookie(&http.Cookie{Name: "refresh_token", Value: old})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("reuse = %d", resp.StatusCode)
	}
	if code := ed.do("POST", "/auth/refresh", nil, nil); code != 401 {
		t.Errorf("session survived token theft: %d", code)
	}
}

// Phases 3 and 4: stories, search, streamed answers with valid citations, history.
func TestStoriesSearchAndAsk(t *testing.T) {
	e := setup(t)
	bridge := e.loadCorpus()
	ed, other := e.login(e.srv, "ed@x.test"), e.login(e.srv, "ed2@x.test")

	for _, sort := range []string{"trending", "latest"} {
		seen, cursor := map[int64]bool{}, ""
		for {
			var page struct {
				Data       []struct{ ID int64 }
				NextCursor *string `json:"next_cursor"`
			}
			if code := ed.do("GET", "/stories?limit=3&sort="+sort+"&cursor="+cursor, nil, &page); code != 200 {
				t.Fatalf("stories = %d", code)
			}
			for _, s := range page.Data {
				if seen[s.ID] {
					t.Errorf("%s: story %d appears twice", sort, s.ID)
				}
				seen[s.ID] = true
			}
			if page.NextCursor == nil {
				break
			}
			cursor = *page.NextCursor
		}
		var total int
		_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM stories").Scan(&total)
		if len(seen) != total || total < 2 {
			t.Errorf("%s: paging returned %d of %d stories", sort, len(seen), total)
		}
	}
	var detail struct{ Articles []struct{ Title string } }
	if code := ed.do("GET", fmt.Sprintf("/stories/%d", bridge), nil, &detail); code != 200 || len(detail.Articles) < 2 {
		t.Errorf("story = %d with %d articles", code, len(detail.Articles))
	}
	if code := ed.do("GET", "/stories/99999", nil, nil); code != 404 {
		t.Errorf("missing story = %d", code)
	}
	var search struct{ Data []struct{ URL string } }
	if code := ed.do("GET", "/search?q=sodium+battery+factory", nil, &search); code != 200 || len(search.Data) == 0 || !strings.Contains(search.Data[0].URL, "battery") {
		t.Errorf("search = %d %+v", code, search)
	}
	if ed.do("GET", "/search?q=sodium+battery&to=2020-01-01", nil, &search); len(search.Data) != 0 {
		t.Error("the date filter was ignored")
	}

	e.fake.Reply = func(r llm.ChatRequest) (string, error) {
		if r.Feature == llm.FeatureRewrite {
			return `{"question":"Which steel firm repairs the Harbour Bridge in Port Velm?"}`, nil
		}
		return "It was closed over cracks [1] in beams [77].", nil
	}
	code, ev := ed.ask(map[string]any{"question": "Why was the Harbour Bridge in Port Velm closed?"})
	if code != 200 || text(ev) != "It was closed over cracks [1] in beams ." {
		t.Fatalf("ask = %d %q", code, text(ev))
	}
	var cites []struct {
		ID  int
		URL string
	}
	_ = json.Unmarshal([]byte(ev[len(ev)-2].data), &cites)
	if ev[len(ev)-2].name != "citations" || len(cites) != 1 || !strings.Contains(cites[0].URL, "bridge") {
		t.Errorf("citations = %+v", cites)
	}
	var done struct {
		ConversationID int64 `json:"conversation_id"`
	}
	_ = json.Unmarshal([]byte(ev[len(ev)-1].data), &done)
	if ev[len(ev)-1].name != "done" || done.ConversationID == 0 {
		t.Fatalf("last event = %+v", ev[len(ev)-1])
	}
	if code, _ := ed.ask(map[string]any{"question": "And who repairs it?", "conversation_id": done.ConversationID}); code != 200 {
		t.Errorf("follow-up = %d", code)
	}
	var msgs struct{ Data []struct{ Role string } }
	path := fmt.Sprintf("/conversations/%d/messages", done.ConversationID)
	if code := ed.do("GET", path, nil, &msgs); code != 200 || len(msgs.Data) != 4 {
		t.Errorf("messages = %d, %d rows", code, len(msgs.Data))
	}
	// Conversations are private.
	if code := other.do("GET", path, nil, nil); code != 404 {
		t.Errorf("another editor read the conversation: %d", code)
	}
	if code, _ := other.ask(map[string]any{"question": "x?", "conversation_id": done.ConversationID}); code != 404 {
		t.Errorf("another editor used the conversation: %d", code)
	}
	if _, ev := ed.ask(map[string]any{"question": "violin turtle marmalade?"}); !strings.Contains(text(ev), "not enough information") {
		t.Errorf("weak evidence gave %q", text(ev))
	}
}

// Phase 7: a provider outage does not stop answers, and limits return 429.
func TestOutageBudgetAndRateLimit(t *testing.T) {
	e := setup(t)
	e.loadCorpus()
	down := &llm.Fake{ID: "down", Reply: func(llm.ChatRequest) (string, error) { return "", &llm.APIError{Provider: "down", Status: 401} }}
	q := map[string]any{"question": "Who won the Northern Cup final?"}
	if code, ev := e.login(e.serve(down, e.fake), "ed@x.test").ask(q); code != 200 || !strings.Contains(text(ev), "[1]") {
		t.Errorf("fallback = %d %q", code, text(ev))
	}
	ed := e.login(e.serve(down), "ed@x.test")
	if code, _ := ed.ask(q); code != 502 {
		t.Errorf("total outage = %d, want 502", code)
	}
	if code := ed.do("GET", "/search?q=cup", nil, nil); code != 200 {
		t.Errorf("search during outage = %d", code)
	}
	var usage struct{ Data []struct{ Feature string } }
	if e.login(e.srv, "admin@x.test").do("GET", "/admin/usage", nil, &usage); len(usage.Data) == 0 {
		t.Error("no usage was recorded")
	}
	if _, err := e.pool.Exec(context.Background(), "UPDATE users SET daily_token_limit = 1 WHERE email='ed@x.test'"); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.login(e.srv, "ed@x.test").ask(q); code != 429 {
		t.Errorf("over budget = %d", code)
	}
	e.cfg.RateLimitPerMinute = 2
	c, last := e.login(e.serve(), "ed2@x.test"), 0
	for range 6 { // More than twice the limit, in case the minute rolls over.
		if last = c.do("GET", "/conversations", nil, nil); last == 429 {
			break
		}
	}
	if last != 429 {
		t.Errorf("rate limit never triggered, last = %d", last)
	}
}

// Phase 5: two API instances deliver the same alert, and reconnecting recovers missed ones.
func TestLiveAlerts(t *testing.T) {
	e := setup(t)
	bridge := e.loadCorpus()
	second := e.serve()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var conns []*websocket.Conn
	for _, srv := range []*httptest.Server{e.srv, second} {
		c := e.login(srv, "ed@x.test")
		var tk struct{ Ticket string }
		c.do("POST", "/ws-ticket", nil, &tk)
		u := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws?ticket=" + tk.Ticket
		conn, _, err := websocket.Dial(ctx, u, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()
		if _, resp, err := websocket.Dial(ctx, u, nil); err == nil || resp.StatusCode != 401 {
			t.Error("a ticket worked twice")
		}
		conns = append(conns, conn)
	}
	testutil.Eventually(t, "both hubs to subscribe", func() bool {
		return e.rdb.PubSubNumSub(ctx, "alerts").Val()["alerts"] == 2
	})
	if err := (&story.TrendEngine{Repo: story.NewRepository(e.pool), Redis: e.rdb, Threshold: 1}).Tick(ctx); err != nil {
		t.Fatal(err)
	}
	var ids [2]int64
	for i, conn := range conns {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var ev story.Event
		if err := json.Unmarshal(raw, &ev); err != nil || ev.Type != "trend.alert" || ev.Data.Title == "" {
			t.Fatalf("event %s, %v", raw, err)
		}
		ids[i] = ev.ID
	}
	if ids[0] != ids[1] {
		t.Errorf("instances sent different alerts: %v", ids)
	}
	var missed struct {
		Data []struct {
			ID      int64
			StoryID int64 `json:"story_id"`
		}
	}
	ed := e.login(e.srv, "ed@x.test")
	ed.do("GET", "/alerts?after_id=0", nil, &missed)
	found := false
	for _, a := range missed.Data {
		found = found || a.StoryID == bridge
	}
	if !found {
		t.Errorf("the bridge alert is missing from %+v", missed.Data)
	}
	last := missed.Data[len(missed.Data)-1].ID
	if ed.do("GET", fmt.Sprintf("/alerts?after_id=%d", last), nil, &missed); len(missed.Data) != 0 {
		t.Errorf("after the last alert there were %d more", len(missed.Data))
	}
}

const goodDraft = `{"headlines":["A","B","C"],"brief":[{"text":"The bridge is closed.","citations":[1]}],"meta_title":"m","meta_description":"d","keywords":["k"]}`

// Phase 6: invalid LLM JSON never reaches the database and unsupported claims are flagged.
func TestDrafts(t *testing.T) {
	e := setup(t)
	bridge := e.loadCorpus()
	ed, other, admin := e.login(e.srv, "ed@x.test"), e.login(e.srv, "ed2@x.test"), e.login(e.srv, "admin@x.test")
	path := fmt.Sprintf("/stories/%d/drafts", bridge)
	count := func() (n int) {
		if err := e.pool.QueryRow(context.Background(), "SELECT count(*) FROM drafts").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, bad := range map[string]string{
		"not json":        "Sure! Here is your draft.",
		"unknown field":   strings.Replace(goodDraft, `"keywords"`, `"extra":1,"keywords"`, 1),
		"missing field":   `{"headlines":["A","B","C"]}`,
		"two headlines":   strings.Replace(goodDraft, `"A",`, "", 1),
		"no citation":     strings.Replace(goodDraft, "[1]", "[]", 1),
		"unknown source":  strings.Replace(goodDraft, "[1]", "[99]", 1),
		"meta title long": strings.Replace(goodDraft, `"m"`, `"`+strings.Repeat("m", 71)+`"`, 1),
	} {
		calls := 0
		e.fake.Reply = func(llm.ChatRequest) (string, error) { calls++; return bad, nil }
		if code := ed.do("POST", path, nil, nil); code != 502 || calls != 2 || count() != 0 {
			t.Errorf("%s: status %d, %d calls, %d rows", name, code, calls, count())
		}
	}
	// The retry includes the validation error and can succeed.
	calls := 0
	e.fake.Reply = func(r llm.ChatRequest) (string, error) {
		if calls++; calls == 1 {
			return strings.Replace(goodDraft, "[1]", "[99]", 1), nil
		}
		if !strings.Contains(r.Messages[0].Content, "cites source 99") {
			return "", errors.New("the validation error is missing from the retry prompt")
		}
		return goodDraft, nil
	}
	type draft struct {
		ID, Version int64
		Body        struct {
			JSONLD map[string]any `json:"json_ld"`
		}
		FactCheck struct {
			Claims []struct{ Claim, Verdict string }
		} `json:"fact_check"`
	}
	var d draft
	if code := ed.do("POST", path, map[string]string{"language": "en"}, &d); code != 201 || d.Version != 1 || d.Body.JSONLD["headline"] != "A" {
		t.Fatalf("draft = %d %+v", code, d)
	}
	// Editing adds a version and keeps the old one.
	var edited, v2 draft
	_ = json.Unmarshal([]byte(goodDraft), &edited)
	var content map[string]any
	_ = json.Unmarshal([]byte(strings.Replace(goodDraft, `"A"`, `"Edited"`, 1)), &content)
	if code := ed.do("POST", fmt.Sprintf("/drafts/%d/versions", d.ID), content, &v2); code != 201 || v2.Version != 2 || count() != 2 {
		t.Errorf("edit = %d %+v", code, v2)
	}
	content["brief"] = []any{}
	if code := ed.do("POST", fmt.Sprintf("/drafts/%d/versions", d.ID), content, nil); code != 400 {
		t.Errorf("invalid edit = %d", code)
	}
	// Only the author and admins see a draft.
	one := fmt.Sprintf("/drafts/%d", d.ID)
	if a, b := other.do("GET", one, nil, nil), admin.do("GET", one, nil, nil); a != 404 || b != 200 {
		t.Errorf("other editor %d, admin %d", a, b)
	}

	e.fake.Reply = func(r llm.ChatRequest) (string, error) {
		p := r.Messages[0].Content
		switch {
		case r.Feature == llm.FeatureClaims:
			return `{"claims":["The Harbour Bridge is closed.","The Harbour Bridge is open.","The Harbour Bridge is pink.","The Harbour Bridge has cracks."]}`, nil
		case strings.Contains(p, "Claim: The Harbour Bridge is closed"):
			return `{"verdict":"supported","explanation":"","source_ids":[1]}`, nil
		case strings.Contains(p, "Claim: The Harbour Bridge is open"):
			return `{"verdict":"contradicted","explanation":"","source_ids":[1]}`, nil
		case strings.Contains(p, "Claim: The Harbour Bridge is pink"):
			return `{"verdict":"not_found","explanation":"","source_ids":[]}`, nil
		}
		return `{"verdict":"supported","explanation":"","source_ids":[42]}`, nil // Claims support but names no real source.
	}
	if code := ed.do("POST", one+"/fact-check", nil, &d); code != 200 {
		t.Fatalf("fact-check = %d", code)
	}
	want := []string{"supported", "contradicted", "not_found", "not_found"}
	for i, c := range d.FactCheck.Claims {
		if c.Verdict != want[i] {
			t.Errorf("%s: %s, want %s", c.Claim, c.Verdict, want[i])
		}
	}
	if len(d.FactCheck.Claims) != 4 {
		t.Errorf("%d claims", len(d.FactCheck.Claims))
	}
}
