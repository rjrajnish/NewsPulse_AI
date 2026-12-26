// Package evals holds the labelled demo corpus and questions.
package evals

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/internal/ingest"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

//go:embed corpus.json
var corpusJSON []byte

//go:embed questions.json
var questionsJSON []byte

type Article struct {
	Slug, Story, Publisher, Title, Content string
}

type Question struct {
	Question   string
	Answerable bool
	Story      string
}

func Corpus() ([]Article, error) {
	var f struct{ Articles []Article }
	if err := json.Unmarshal(corpusJSON, &f); err != nil {
		return nil, fmt.Errorf("read corpus: %w", err)
	}
	return f.Articles, nil
}

func Questions() ([]Question, error) {
	var f struct{ Questions []Question }
	if err := json.Unmarshal(questionsJSON, &f); err != nil {
		return nil, fmt.Errorf("read questions: %w", err)
	}
	return f.Questions, nil
}

// URL is the reserved-domain address a demo article is stored under.
func (a Article) URL() string { return "https://demo.example/" + a.Slug }

// Row converts a demo article into an insertable row.
func (a Article) Row(src db.Source, at time.Time) db.InsertArticleParams {
	return ingest.NewArticle(src, a.URL(), a.Title, a.Content, at)
}
