package draft

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
	"github.com/rjrajnish/newspulse-ai/backend/internal/rag"
)

const (
	draftPrompt     = "draft_v1"
	manualVersion   = "manual"
	chunksPerSource = 2
	maxChunks       = 12
	maxClaims       = 12
	evidencePerItem = 5
)

// Verdicts of a claim check.
const (
	Supported    = "supported"
	Contradicted = "contradicted"
	NotFound     = "not_found"
)

type Service struct {
	repo      *Repository
	chat      llm.ChatProvider
	retriever *rag.Retriever
}

func NewService(repo *Repository, chat llm.ChatProvider, ret *rag.Retriever) *Service {
	return &Service{repo, chat, ret}
}

// Generate writes a new draft version for a story.
func (s *Service) Generate(ctx context.Context, userID, storyID int64, language string) (db.Draft, error) {
	if _, err := s.repo.GetStory(ctx, storyID); err != nil {
		return db.Draft{}, err
	}
	chunks, err := s.repo.SelectDraftChunks(ctx, db.SelectDraftChunksParams{StoryID: storyID, PerSource: chunksPerSource, MaxRows: maxChunks})
	if err != nil {
		return db.Draft{}, fmt.Errorf("select sources: %w", err)
	}
	if len(chunks) == 0 {
		return db.Draft{}, httpapi.Conflict("This story has no processed articles yet.")
	}
	prompt := make([]rag.PromptSource, len(chunks))
	body := Body{Sources: make([]Source, len(chunks))}
	for i, c := range chunks {
		prompt[i] = rag.NewPromptSource(i+1, c.Title, c.Publisher, c.PublishedAt, c.Content)
		body.Sources[i] = Source{i + 1, c.ArticleID, c.Title, c.CanonicalUrl, c.Publisher, c.PublishedAt}
	}
	data := map[string]any{"Language": language, "Sources": prompt, "PreviousError": ""}
	for attempt := 1; ; attempt++ {
		var c Content
		err := s.generateJSON(ctx, llm.ChatRequest{Feature: llm.FeatureDraft, UserID: userID, Tier: llm.Strong, Temperature: 0.5}, draftPrompt, data, &c)
		if err == nil {
			err = wrapInvalid(c.Validate(len(chunks)))
		}
		if err == nil {
			body.Content = c
			break
		}
		var bad invalidReply
		if !errors.As(err, &bad) {
			return db.Draft{}, err
		}
		slog.Warn("draft rejected", "story_id", storyID, "attempt", attempt, "error", err)
		if attempt == 2 {
			return db.Draft{}, &httpapi.Error{Status: 502, Code: "INVALID_LLM_OUTPUT", Message: "The AI returned an unusable draft twice. Try again."}
		}
		data["PreviousError"] = bad.Error()
	}
	body.JSONLD = jsonLD(body.Content, language, time.Now())
	return s.repo.Save(ctx, userID, storyID, language, body, draftPrompt)
}

// invalidReply marks output that broke the schema, which is worth one more try.
type invalidReply struct{ error }

func wrapInvalid(err error) error {
	if err == nil {
		return nil
	}
	return invalidReply{err}
}

func (s *Service) generateJSON(ctx context.Context, req llm.ChatRequest, prompt string, data, into any) error {
	text, err := rag.Render(prompt, data)
	if err != nil {
		return err
	}
	req.JSON = true
	req.Messages = []llm.Message{{Role: "user", Content: text}}
	resp, err := s.chat.Generate(ctx, req)
	if err != nil {
		return fmt.Errorf("%s: %w", req.Feature, err)
	}
	return wrapInvalid(llm.DecodeJSON(resp.Text, into))
}

// SaveEdit stores an editor's changes as a new version. Sources come from the version that was edited.
func (s *Service) SaveEdit(ctx context.Context, u httpapi.User, draftID int64, c Content) (db.Draft, error) {
	d, body, err := s.load(ctx, u, draftID)
	if err != nil {
		return db.Draft{}, err
	}
	if err := c.Validate(len(body.Sources)); err != nil {
		return db.Draft{}, httpapi.BadRequest(strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	body.Content = c
	body.JSONLD = jsonLD(c, d.Language, time.Now())
	return s.repo.Save(ctx, u.ID, d.StoryID, d.Language, body, manualVersion)
}

func (s *Service) load(ctx context.Context, u httpapi.User, id int64) (db.Draft, Body, error) {
	var body Body
	d, err := s.Get(ctx, u, id)
	if err != nil {
		return d, body, err
	}
	if err := json.Unmarshal(d.Body, &body); err != nil {
		return d, body, fmt.Errorf("decode draft %d: %w", id, err)
	}
	return d, body, nil
}

// Get returns a draft if the user wrote it or is an admin.
func (s *Service) Get(ctx context.Context, u httpapi.User, id int64) (db.Draft, error) {
	return s.repo.GetDraft(ctx, db.GetDraftParams{ID: id, UserID: u.ID, IsAdmin: u.IsAdmin()})
}

func (s *Service) List(ctx context.Context, u httpapi.User, storyID int64) ([]db.Draft, error) {
	return s.repo.ListDrafts(ctx, db.ListDraftsParams{StoryID: storyID, UserID: u.ID, IsAdmin: u.IsAdmin()})
}

// Claim is one checked statement.
type Claim struct {
	Claim       string         `json:"claim"`
	Verdict     string         `json:"verdict"`
	Explanation string         `json:"explanation"`
	Sources     []rag.Citation `json:"sources"`
}

// FactCheck is the stored report.
type FactCheck struct {
	CheckedAt time.Time `json:"checked_at"`
	Claims    []Claim   `json:"claims"`
}

// Check extracts claims from a draft and compares each with evidence from the archive.
func (s *Service) Check(ctx context.Context, u httpapi.User, draftID int64) (db.Draft, error) {
	d, body, err := s.load(ctx, u, draftID)
	if err != nil {
		return d, err
	}
	texts := make([]string, len(body.Brief))
	for i, p := range body.Brief {
		texts[i] = p.Text
	}
	var out struct {
		Claims []string `json:"claims"`
	}
	err = s.generateJSON(ctx, llm.ChatRequest{Feature: llm.FeatureClaims, UserID: u.ID, Tier: llm.Fast}, "claims_v1",
		map[string]any{"Text": strings.Join(texts, "\n")}, &out)
	if err == nil && len(out.Claims) == 0 {
		err = wrapInvalid(errors.New("no claims were found"))
	}
	if err != nil {
		return d, asBadOutput(err)
	}
	claims := out.Claims[:min(len(out.Claims), maxClaims)]
	report := FactCheck{CheckedAt: time.Now().UTC(), Claims: make([]Claim, len(claims))}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(3)
	for i, text := range claims {
		g.Go(func() error {
			var err error
			report.Claims[i], err = s.checkClaim(gctx, u.ID, text)
			return err
		})
	}
	if err := g.Wait(); err != nil {
		return d, asBadOutput(err)
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return d, fmt.Errorf("encode fact-check: %w", err)
	}
	return s.repo.SetFactCheck(ctx, db.SetFactCheckParams{ID: d.ID, FactCheck: raw})
}

func asBadOutput(err error) error {
	var bad invalidReply
	if errors.As(err, &bad) {
		slog.Warn("fact-check output rejected", "error", err)
		return &httpapi.Error{Status: 502, Code: "INVALID_LLM_OUTPUT", Message: "The AI returned an unusable fact-check. Try again."}
	}
	return err
}

func (s *Service) checkClaim(ctx context.Context, userID int64, text string) (Claim, error) {
	c := Claim{Claim: text, Verdict: NotFound, Explanation: "No matching source was found.", Sources: []rag.Citation{}}
	res, err := s.retriever.Search(ctx, text, rag.Filters{}, evidencePerItem, 1)
	if err != nil || len(res.Chunks) == 0 {
		return c, err
	}
	src := make([]rag.PromptSource, len(res.Chunks))
	for i, ch := range res.Chunks {
		src[i] = rag.NewPromptSource(i+1, ch.Title, ch.Publisher, ch.PublishedAt, ch.Content)
	}
	var out struct {
		Verdict     string `json:"verdict"`
		Explanation string `json:"explanation"`
		SourceIDs   []int  `json:"source_ids"`
	}
	if err := s.generateJSON(ctx, llm.ChatRequest{Feature: llm.FeatureClaimCheck, UserID: userID, Tier: llm.Strong}, "claim_check_v1",
		map[string]any{"Claim": text, "Sources": src}, &out); err != nil {
		return c, err
	}
	for _, n := range out.SourceIDs {
		if n >= 1 && n <= len(res.Chunks) {
			ch := res.Chunks[n-1]
			c.Sources = append(c.Sources, rag.Citation{ID: n, ArticleID: ch.ArticleID, Title: ch.Title, URL: ch.CanonicalUrl,
				Publisher: ch.Publisher, PublishedAt: ch.PublishedAt})
		}
	}
	switch {
	case out.Verdict != Supported && out.Verdict != Contradicted:
		c.Explanation = out.Explanation
		c.Sources = []rag.Citation{}
	case len(c.Sources) == 0: // A verdict without evidence is not a verdict.
		c.Explanation = "The check named no valid source."
	default:
		c.Verdict, c.Explanation = out.Verdict, out.Explanation
	}
	return c, nil
}
