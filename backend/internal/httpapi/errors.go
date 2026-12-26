// Package httpapi holds the router, middleware and response helpers shared by every feature.
package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/rjrajnish/newspulse-ai/backend/internal/llm"
)

// Error is an error that is safe to show to the client.
type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

func BadRequest(msg string) *Error   { return &Error{http.StatusBadRequest, "INVALID_INPUT", msg} }
func Unauthorized(msg string) *Error { return &Error{http.StatusUnauthorized, "UNAUTHORIZED", msg} }
func NotFound(what string) *Error {
	return &Error{http.StatusNotFound, "NOT_FOUND", what + " was not found."}
}
func Conflict(msg string) *Error { return &Error{http.StatusConflict, "CONFLICT", msg} }

// AsError maps any error to a client-safe one. Unknown errors become a generic 500.
func AsError(err error) *Error {
	var e *Error
	var pg *pgconn.PgError
	switch {
	case errors.As(err, &e):
		return e
	case errors.Is(err, llm.ErrBudget):
		return &Error{http.StatusTooManyRequests, "BUDGET_EXCEEDED", "Your daily AI token budget is used up. It resets at midnight."}
	case errors.Is(err, llm.ErrUnavailable):
		return &Error{http.StatusBadGateway, "LLM_UNAVAILABLE", "The AI provider is not responding. Try again shortly."}
	case errors.Is(err, pgx.ErrNoRows):
		return NotFound("The item")
	case errors.As(err, &pg) && pg.Code == "23505":
		return Conflict("That already exists.")
	}
	return &Error{http.StatusInternalServerError, "INTERNAL", "Something went wrong."}
}

// Fail writes the standard error body and stops the handler chain.
func Fail(c *gin.Context, err error) {
	e := AsError(err)
	if e.Status >= 500 {
		slog.ErrorContext(c, "request failed", "request_id", c.GetString("request_id"), "path", c.FullPath(), "error", err)
	}
	c.AbortWithStatusJSON(e.Status, gin.H{"error": gin.H{"code": e.Code, "message": e.Message, "request_id": c.GetString("request_id")}})
}

// Bind decodes a JSON body and reports a 400 on failure.
func Bind(c *gin.Context, into any) bool {
	if err := c.ShouldBindJSON(into); err != nil {
		Fail(c, BadRequest("The request body is invalid: "+err.Error()))
		return false
	}
	return true
}

// ID reads a positive integer path parameter.
func ID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		Fail(c, BadRequest("The ID must be a positive number."))
		return 0, false
	}
	return id, true
}

// EncodeCursor and DecodeCursor turn keyset positions into opaque strings.
func EncodeCursor(v any) string {
	b, _ := json.Marshal(v) // Cursors are plain structs, which always marshal.
	return base64.RawURLEncoding.EncodeToString(b)
}

func DecodeCursor(s string, into any) error {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		err = json.Unmarshal(b, into)
	}
	if err != nil {
		return BadRequest("The cursor is invalid.")
	}
	return nil
}

// DateRange parses YYYY-MM-DD bounds. The end date is inclusive; the returned end is exclusive.
func DateRange(from, to string, defaultFrom time.Time) (time.Time, time.Time, error) {
	start, end := defaultFrom, time.Now().UTC().AddDate(0, 0, 1)
	var err error
	if from != "" {
		if start, err = time.Parse(time.DateOnly, from); err != nil {
			return start, end, BadRequest("The from date must look like 2026-12-01.")
		}
	}
	if to != "" {
		if end, err = time.Parse(time.DateOnly, to); err != nil {
			return start, end, BadRequest("The to date must look like 2026-12-01.")
		}
		end = end.AddDate(0, 0, 1)
	}
	return start, end, nil
}
