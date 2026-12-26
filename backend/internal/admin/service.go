// Package admin manages users, their LLM budgets and the usage report.
package admin

import (
	"context"
	"net/mail"
	"strings"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/internal/auth"
	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

type Service struct{ repo *Repository }

func NewService(repo *Repository) *Service { return &Service{repo} }

type NewUser struct {
	Email           string `json:"email" binding:"required,max=320"`
	Password        string `json:"password" binding:"required,min=10,max=200"`
	Role            string `json:"role" binding:"required,oneof=editor admin"`
	DailyTokenLimit *int32 `json:"daily_token_limit" binding:"omitempty,min=0"`
}

type UserPatch struct {
	Role            *string `json:"role" binding:"omitempty,oneof=editor admin"`
	DailyTokenLimit *int32  `json:"daily_token_limit" binding:"omitempty,min=0"`
}

func (s *Service) Users(ctx context.Context) ([]db.ListUsersWithUsageRow, error) {
	return s.repo.ListUsersWithUsage(ctx)
}

func (s *Service) CreateUser(ctx context.Context, in NewUser) (db.CreateUserRow, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	if a, err := mail.ParseAddress(email); err != nil || a.Address != email {
		return db.CreateUserRow{}, httpapi.BadRequest("The email address is not valid.")
	}
	limit := int32(200000)
	if in.DailyTokenLimit != nil {
		limit = *in.DailyTokenLimit
	}
	return s.repo.CreateUser(ctx, db.CreateUserParams{Email: email, PasswordHash: auth.HashPassword(in.Password),
		Role: in.Role, DailyTokenLimit: limit})
}

func (s *Service) UpdateUser(ctx context.Context, caller, id int64, in UserPatch) (db.UpdateUserRow, error) {
	if caller == id && in.Role != nil && *in.Role != "admin" {
		return db.UpdateUserRow{}, httpapi.BadRequest("You cannot remove your own admin role.")
	}
	return s.repo.UpdateUser(ctx, db.UpdateUserParams{ID: id, Role: in.Role, DailyTokenLimit: in.DailyTokenLimit})
}

func (s *Service) Usage(ctx context.Context, from, to time.Time) ([]db.UsageByDayRow, error) {
	return s.repo.UsageByDay(ctx, db.UsageByDayParams{FromDate: from, ToDate: to})
}
