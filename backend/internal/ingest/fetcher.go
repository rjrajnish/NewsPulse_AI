// Package ingest turns feeds into indexed articles.
package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"syscall"
	"time"

	"github.com/temoto/robotstxt"
	"golang.org/x/time/rate"

	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

const (
	userAgent    = "NewsPulseBot/1.0"
	fetchTimeout = 10 * time.Second
	maxFeedBytes = 5 << 20
	robotsTTL    = 6 * time.Hour
)

// extraBlocked lists ranges that netip does not classify as private.
var extraBlocked = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/23", "2001:db8::/32", "2002::/16"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

var errBlockedIP = errors.New("the address is not a public IP")

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range extraBlocked {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// guardDial runs after DNS resolution on every connection, so redirects and DNS rebinding are covered too.
func guardDial(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return fmt.Errorf("parse address: %w", err)
	}
	if !publicIP(ap.Addr()) {
		return errBlockedIP
	}
	return nil
}

// Fetched is the result of one feed request.
type Fetched struct {
	NotModified  bool
	Body         []byte
	ETag         *string
	LastModified *string
}

type robotsEntry struct {
	group   *robotstxt.Group
	expires time.Time
}

type Fetcher struct {
	client   *http.Client
	mu       sync.Mutex
	limiters map[string]*rate.Limiter
	robots   map[string]robotsEntry
}

func NewFetcher() *Fetcher { return newFetcher(guardDial) }

func newFetcher(control func(string, string, syscall.RawConn) error) *Fetcher {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: control}
	return &Fetcher{limiters: map[string]*rate.Limiter{}, robots: map[string]robotsEntry{}, client: &http.Client{
		Timeout: fetchTimeout,
		// No proxy: a proxy would resolve the address itself and bypass the IP check.
		Transport: &http.Transport{DialContext: d.DialContext, MaxIdleConnsPerHost: 2, IdleConnTimeout: 90 * time.Second,
			TLSHandshakeTimeout: 5 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("redirect to an unsupported scheme")
			}
			return nil
		},
	}}
}

// Fetch downloads a feed politely: robots.txt, one request per second per domain, and cache validators.
func (f *Fetcher) Fetch(ctx context.Context, src db.Source) (Fetched, error) {
	u, err := url.Parse(src.FeedUrl)
	if err != nil {
		return Fetched{}, fmt.Errorf("parse feed url: %w", err)
	}
	if ok, err := f.allowed(ctx, u); err != nil {
		return Fetched{}, err
	} else if !ok {
		return Fetched{}, errors.New("robots.txt disallows this feed")
	}
	if err := f.limiter(u.Hostname()).Wait(ctx); err != nil {
		return Fetched{}, fmt.Errorf("rate limit: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.FeedUrl, nil)
	if err != nil {
		return Fetched{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/xml;q=0.9, */*;q=0.5")
	if src.Etag != nil {
		req.Header.Set("If-None-Match", *src.Etag)
	}
	if src.LastModified != nil {
		req.Header.Set("If-Modified-Since", *src.LastModified)
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return Fetched{}, fmt.Errorf("fetch feed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified {
		return Fetched{NotModified: true, ETag: src.Etag, LastModified: src.LastModified}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return Fetched{}, fmt.Errorf("feed returned status %d", resp.StatusCode)
	}
	body, err := readLimited(resp.Body, maxFeedBytes)
	if err != nil {
		return Fetched{}, err
	}
	return Fetched{Body: body, ETag: header(resp, "ETag"), LastModified: header(resp, "Last-Modified")}, nil
}

func (f *Fetcher) limiter(host string) *rate.Limiter {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, ok := f.limiters[host]
	if !ok {
		l = rate.NewLimiter(rate.Every(time.Second), 2)
		f.limiters[host] = l
	}
	return l
}

func (f *Fetcher) allowed(ctx context.Context, u *url.URL) (bool, error) {
	origin := u.Scheme + "://" + u.Host
	f.mu.Lock()
	e, ok := f.robots[origin]
	f.mu.Unlock()
	if !ok || time.Now().After(e.expires) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/robots.txt", nil)
		if err != nil {
			return false, fmt.Errorf("build robots request: %w", err)
		}
		req.Header.Set("User-Agent", userAgent)
		resp, err := f.client.Do(req)
		if err != nil {
			return false, fmt.Errorf("fetch robots.txt: %w", err)
		}
		defer resp.Body.Close()
		body, err := readLimited(resp.Body, 512<<10)
		if err != nil {
			return false, fmt.Errorf("read robots.txt: %w", err)
		}
		data, err := robotstxt.FromStatusAndBytes(resp.StatusCode, body)
		if err != nil {
			return false, fmt.Errorf("parse robots.txt: %w", err)
		}
		e = robotsEntry{data.FindGroup(userAgent), time.Now().Add(robotsTTL)}
		if resp.StatusCode >= 500 {
			e.expires = time.Now().Add(5 * time.Minute) // A server error means "disallow" for now.
		}
		f.mu.Lock()
		f.robots[origin] = e
		f.mu.Unlock()
	}
	return e.group.Test(u.RequestURI()), nil
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("the response is larger than %d bytes", limit)
	}
	return b, nil
}

func header(r *http.Response, name string) *string {
	if v := r.Header.Get(name); v != "" {
		return &v
	}
	return nil
}
