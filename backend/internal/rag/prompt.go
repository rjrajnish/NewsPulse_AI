package rag

import (
	"fmt"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/prompts"
)

var templates = template.Must(template.ParseFS(prompts.FS, "*.tmpl"))

// PromptSource is one numbered source inside a prompt.
type PromptSource struct {
	ID                                     int
	Title, Publisher, PublishedAt, Content string
}

// NewPromptSource cleans untrusted text so it cannot close the <sources> block.
func NewPromptSource(id int, title, publisher string, published time.Time, content string) PromptSource {
	return PromptSource{ID: id, Title: oneLine(clean(title)), Publisher: oneLine(clean(publisher)),
		PublishedAt: published.Format(time.DateOnly), Content: clean(content)}
}

var fenceRE = regexp.MustCompile(`(?i)<\s*/?\s*(sources|conversation|draft)\s*>`)

func clean(s string) string { return fenceRE.ReplaceAllString(s, "") }

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// Render fills the named prompt, for example "answer_v1".
func Render(name string, data any) (string, error) {
	var sb strings.Builder
	if err := templates.ExecuteTemplate(&sb, name+".tmpl", data); err != nil {
		return "", fmt.Errorf("render prompt %s: %w", name, err)
	}
	return sb.String(), nil
}
