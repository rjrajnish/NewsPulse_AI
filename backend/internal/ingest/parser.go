package ingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/mmcdole/gofeed"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

const maxItems = 200

// Parse extracts articles from a feed. Items without a usable link or title are skipped.
func Parse(body []byte, src db.Source, now time.Time) ([]db.InsertArticleParams, error) {
	feed, err := gofeed.NewParser().Parse(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("parse feed: %w", err)
	}
	var out []db.InsertArticleParams
	for _, it := range feed.Items {
		if len(out) == maxItems {
			break
		}
		link, err := NormalizeURL(it.Link, src.FeedUrl)
		title := strings.Join(strings.Fields(CleanHTML(it.Title)), " ")
		if err != nil || title == "" {
			continue
		}
		text := CleanHTML(it.Content)
		if d := CleanHTML(it.Description); len(d) > len(text) {
			text = d
		}
		if text == "" {
			text = title
		}
		out = append(out, NewArticle(src, link, title, text, published(it, now)))
	}
	return out, nil
}

// NewArticle fills the derived fields.
func NewArticle(src db.Source, link, title, text string, at time.Time) db.InsertArticleParams {
	return db.InsertArticleParams{SourceID: src.ID, CanonicalUrl: link, Title: title, Content: text,
		ContentHash: ContentHash(title, text), Language: detectLanguage(title+" "+text, src.Language), PublishedAt: at}
}

func published(it *gofeed.Item, now time.Time) time.Time {
	at := now
	if it.PublishedParsed != nil {
		at = *it.PublishedParsed
	} else if it.UpdatedParsed != nil {
		at = *it.UpdatedParsed
	}
	if at.After(now) || at.Year() < 1990 { // Bad clocks would distort trends.
		return now
	}
	return at
}

var trackingParam = regexp.MustCompile(`(?i)^(utm_.*|fbclid|gclid|dclid|msclkid|igshid|mc_cid|mc_eid|_ga|cmpid|ns_.*|at_(medium|campaign|link.*|custom.*))$`)

// NormalizeURL resolves a link and removes parts that do not identify the article.
func NormalizeURL(raw, base string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", fmt.Errorf("parse base url: %w", err)
	}
	u, err := b.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("parse link: %w", err)
	}
	if strings.TrimSpace(raw) == "" || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("unusable link %q", raw)
	}
	u.Host = strings.ToLower(u.Host)
	if p := u.Port(); (u.Scheme == "http" && p == "80") || (u.Scheme == "https" && p == "443") {
		u.Host = strings.TrimSuffix(u.Host, ":"+p)
	}
	u.User, u.Fragment, u.RawFragment = nil, "", ""
	q := u.Query()
	for k := range q {
		if trackingParam.MatchString(k) {
			q.Del(k)
		}
	}
	u.RawQuery = q.Encode() // Also sorts the parameters.
	if len(u.Path) > 1 {
		u.Path, u.RawPath = strings.TrimSuffix(u.Path, "/"), strings.TrimSuffix(u.RawPath, "/")
	} else {
		u.Path = "/"
	}
	return u.String(), nil
}

// ContentHash ignores case and spacing. Short texts include the title, because stubs such as
// "Read the full story" are shared by unrelated articles.
func ContentHash(title, text string) string {
	if len([]rune(text)) < 200 {
		text = title + "\n" + text
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.Join(strings.Fields(text), " "))))
	return hex.EncodeToString(sum[:])
}

func detectLanguage(text, fallback string) string {
	letters, devanagari := 0, 0
	for _, r := range text {
		if unicode.IsLetter(r) {
			letters++
			if unicode.Is(unicode.Devanagari, r) {
				devanagari++
			}
		}
	}
	// Marathi and Nepali share the script, so trust a source that is set to one of them.
	if devanagari*2 > letters && fallback == "en" {
		return "hi"
	}
	return fallback
}

var skipTags = map[atom.Atom]bool{atom.Script: true, atom.Style: true, atom.Nav: true, atom.Aside: true, atom.Footer: true,
	atom.Header: true, atom.Form: true, atom.Iframe: true, atom.Noscript: true, atom.Button: true, atom.Svg: true, atom.Template: true}

var blockTags = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Br: true, atom.Li: true, atom.Ul: true, atom.Ol: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true, atom.Blockquote: true, atom.Tr: true,
	atom.Table: true, atom.Section: true, atom.Article: true, atom.Figcaption: true, atom.Figure: true}

var boilerplate = regexp.MustCompile(`(?i)^(read (more|the full (story|article)).{0,40}|continue reading.{0,80}|click here.{0,60}|advertisement|also read\b.*|share this.{0,40}|sign up for .{0,80}|subscribe (to|now).{0,80}|the post .+ appeared first on .+)$`)

// CleanHTML returns plain-text paragraphs without markup, page furniture or repeated lines.
func CleanHTML(s string) string {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return ""
	}
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && skipTags[n.DataAtom] {
			return
		}
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
		}
		block := n.Type == html.ElementNode && blockTags[n.DataAtom]
		if block {
			sb.WriteString("\n\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if block {
			sb.WriteString("\n\n")
		}
	}
	walk(doc)
	var paras []string
	seen := map[string]bool{}
	for _, p := range strings.Split(strings.ReplaceAll(sb.String(), "\r\n", "\n"), "\n\n") {
		p = strings.Join(strings.Fields(strings.ReplaceAll(p, "\x00", "")), " ")
		if p == "" || seen[p] || boilerplate.MatchString(p) {
			continue
		}
		seen[p] = true
		paras = append(paras, p)
	}
	return strings.ToValidUTF8(strings.Join(paras, "\n\n"), "")
}
