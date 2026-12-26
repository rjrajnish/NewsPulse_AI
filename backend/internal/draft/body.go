// Package draft generates, versions and fact-checks news briefs.
package draft

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Paragraph is one part of the brief with its source numbers.
type Paragraph struct {
	Text      string `json:"text"`
	Citations []int  `json:"citations"`
}

// Content is what the model, or an editor, writes.
type Content struct {
	Headlines       []string    `json:"headlines"`
	Brief           []Paragraph `json:"brief"`
	MetaTitle       string      `json:"meta_title"`
	MetaDescription string      `json:"meta_description"`
	Keywords        []string    `json:"keywords"`
}

// Source is a numbered article that the brief can cite.
type Source struct {
	ID          int       `json:"id"`
	ArticleID   int64     `json:"article_id"`
	Title       string    `json:"title"`
	URL         string    `json:"url"`
	Publisher   string    `json:"publisher"`
	PublishedAt time.Time `json:"published_at"`
}

// Body is the stored JSON.
type Body struct {
	Content
	Sources []Source       `json:"sources"`
	JSONLD  map[string]any `json:"json_ld"`
}

// Validate trims the content and checks every rule. The message is written for the model and the editor.
func (c *Content) Validate(sources int) error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	text := func(name string, s *string, limit int) {
		*s = strings.TrimSpace(*s)
		if n := utf8.RuneCountInString(*s); n == 0 || n > limit {
			fail("%s must have 1 to %d characters", name, limit)
		}
	}
	if len(c.Headlines) != 3 {
		fail("headlines must have exactly 3 items")
	}
	for i := range c.Headlines {
		text(fmt.Sprintf("headline %d", i+1), &c.Headlines[i], 200)
	}
	if len(c.Brief) < 1 || len(c.Brief) > 20 {
		fail("brief must have 1 to 20 paragraphs")
	}
	for i := range c.Brief {
		p := &c.Brief[i]
		text(fmt.Sprintf("paragraph %d", i+1), &p.Text, 3000)
		if len(p.Citations) == 0 {
			fail("paragraph %d must cite at least one source", i+1)
		}
		for _, n := range p.Citations {
			if n < 1 || n > sources {
				fail("paragraph %d cites source %d, but only 1 to %d exist", i+1, n, sources)
			}
		}
		slices.Sort(p.Citations)
		p.Citations = slices.Compact(p.Citations)
	}
	text("meta_title", &c.MetaTitle, 70)
	text("meta_description", &c.MetaDescription, 170)
	if len(c.Keywords) < 1 || len(c.Keywords) > 10 {
		fail("keywords must have 1 to 10 items")
	}
	for i := range c.Keywords {
		text(fmt.Sprintf("keyword %d", i+1), &c.Keywords[i], 60)
	}
	return errors.Join(errs...)
}

// jsonLD builds schema.org markup from validated fields only.
func jsonLD(c Content, language string, now time.Time) map[string]any {
	return map[string]any{
		"@context": "https://schema.org", "@type": "NewsArticle",
		"headline": c.Headlines[0], "alternativeHeadline": c.Headlines[1], "description": c.MetaDescription,
		"keywords": c.Keywords, "inLanguage": language, "dateCreated": now.UTC().Format(time.RFC3339),
	}
}
