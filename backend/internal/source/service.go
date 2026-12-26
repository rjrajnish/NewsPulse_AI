// Package source lets admins manage news feeds.
package source

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service { return &Service{repo} }

// Input is used for both create and update. Nil fields are left unchanged on update.
type Input struct {
	Name        *string `json:"name"`
	FeedURL     *string `json:"feed_url"`
	Language    *string `json:"language"`
	PollSeconds *int32  `json:"poll_seconds"`
	IsActive    *bool   `json:"is_active"`
}

var langRE = regexp.MustCompile(`^[a-z]{2,3}$`)

func (in *Input) validate() error {
	if in.Name != nil {
		*in.Name = strings.TrimSpace(*in.Name)
		if *in.Name == "" || len(*in.Name) > 200 {
			return httpapi.BadRequest("The name must be 1 to 200 characters.")
		}
	}
	if in.FeedURL != nil {
		*in.FeedURL = strings.TrimSpace(*in.FeedURL)
		u, err := url.Parse(*in.FeedURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return httpapi.BadRequest("The feed URL must be a full http or https address.")
		}
	}
	if in.Language != nil && !langRE.MatchString(*in.Language) {
		return httpapi.BadRequest("The language must be a code such as en or hi.")
	}
	if in.PollSeconds != nil && (*in.PollSeconds < 30 || *in.PollSeconds > 86400) {
		return httpapi.BadRequest("The poll interval must be 30 to 86400 seconds.")
	}
	return nil
}

func (s *Service) List(ctx context.Context) ([]db.Source, error) { return s.repo.ListSources(ctx) }

func (s *Service) Create(ctx context.Context, in Input) (db.Source, error) {
	if in.Name == nil || in.FeedURL == nil {
		return db.Source{}, httpapi.BadRequest("The name and feed URL are required.")
	}
	if err := in.validate(); err != nil {
		return db.Source{}, err
	}
	p := db.CreateSourceParams{Name: *in.Name, FeedUrl: *in.FeedURL, Language: "en", PollSeconds: 120}
	if in.Language != nil {
		p.Language = *in.Language
	}
	if in.PollSeconds != nil {
		p.PollSeconds = *in.PollSeconds
	}
	return s.repo.CreateSource(ctx, p)
}

func (s *Service) Update(ctx context.Context, id int64, in Input) (db.Source, error) {
	if err := in.validate(); err != nil {
		return db.Source{}, err
	}
	return s.repo.UpdateSource(ctx, db.UpdateSourceParams{ID: id, Name: in.Name, FeedUrl: in.FeedURL,
		Language: in.Language, PollSeconds: in.PollSeconds, IsActive: in.IsActive})
}
