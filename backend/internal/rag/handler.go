package rag

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc} }

func (h *Handler) Register(g httpapi.Groups) {
	g.Editor.GET("/search", h.search)
	g.Editor.POST("/ask", h.ask)
	g.Editor.GET("/conversations", h.conversations)
	g.Editor.GET("/conversations/:id/messages", h.messages)
}

func (h *Handler) search(c *gin.Context) {
	q := strings.TrimSpace(c.Query("q"))
	if q == "" || len(q) > 1000 {
		httpapi.Fail(c, httpapi.BadRequest("Enter a search of up to 1000 characters."))
		return
	}
	from, to, err := httpapi.DateRange(c.Query("from"), c.Query("to"), time.Time{})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	f := Filters{From: from, To: to, Language: c.Query("language")}
	if s := c.Query("source_id"); s != "" {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			httpapi.Fail(c, httpapi.BadRequest("The source_id must be a number."))
			return
		}
		f.SourceIDs = []int64{id}
	}
	hits, degraded, err := h.svc.Search(c, q, f)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": hits, "degraded": degraded})
}

func (h *Handler) ask(c *gin.Context) {
	var in struct {
		ConversationID *int64 `json:"conversation_id"`
		Question       string `json:"question" binding:"required,max=2000"`
		Filters        struct {
			From      string  `json:"from"`
			To        string  `json:"to"`
			Language  string  `json:"language"`
			SourceIDs []int64 `json:"source_ids"`
		} `json:"filters"`
	}
	if !httpapi.Bind(c, &in) {
		return
	}
	if strings.TrimSpace(in.Question) == "" {
		httpapi.Fail(c, httpapi.BadRequest("Enter a question."))
		return
	}
	from, to, err := httpapi.DateRange(in.Filters.From, in.Filters.To, time.Time{})
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	started := false
	send := func(event string, data any) error {
		if !started { // Errors before the first event can still use a normal status code.
			started = true
			c.Header("Content-Type", "text/event-stream")
			c.Header("Cache-Control", "no-cache")
			c.Header("X-Accel-Buffering", "no")
		}
		raw, err := json.Marshal(data)
		if err != nil {
			return fmt.Errorf("encode event: %w", err)
		}
		if _, err := fmt.Fprintf(c.Writer, "event: %s\ndata: %s\n\n", event, raw); err != nil {
			return fmt.Errorf("write event: %w", err)
		}
		c.Writer.Flush()
		return nil
	}
	a, err := h.svc.Ask(c, Question{UserID: httpapi.CurrentUser(c).ID, ConversationID: in.ConversationID, Text: in.Question,
		Filters: Filters{From: from, To: to, Language: in.Filters.Language, SourceIDs: in.Filters.SourceIDs}},
		func(t string) error { return send("token", gin.H{"text": t}) })
	if c.Request.Context().Err() != nil {
		return // The editor cancelled.
	}
	if err != nil {
		if !started {
			httpapi.Fail(c, err)
			return
		}
		e := httpapi.AsError(err)
		slog.Error("answer failed mid-stream", "request_id", c.GetString("request_id"), "error", err)
		_ = send("error", gin.H{"code": e.Code, "message": e.Message, "request_id": c.GetString("request_id")})
		return
	}
	if send("citations", a.Citations) == nil {
		_ = send("done", gin.H{"conversation_id": a.ConversationID, "message_id": a.MessageID})
	}
}

func (h *Handler) conversations(c *gin.Context) {
	rows, err := h.svc.Conversations(c, httpapi.CurrentUser(c).ID)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}

func (h *Handler) messages(c *gin.Context) {
	id, ok := httpapi.ID(c)
	if !ok {
		return
	}
	rows, err := h.svc.Messages(c, httpapi.CurrentUser(c).ID, id)
	if err != nil {
		httpapi.Fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows})
}
