// Package auth handles login, JWT access tokens and rotating refresh tokens.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"

	"github.com/rjrajnish/newspulse-ai/backend/internal/httpapi"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

const (
	AccessTTL  = 15 * time.Minute
	RefreshTTL = 14 * 24 * time.Hour
	// Two tabs can race to refresh. Reuse inside this window is treated as a race, not theft.
	reuseGrace = 30 * time.Second
)

type Service struct {
	repo   *Repository
	secret []byte
	dummy  string
}

func NewService(repo *Repository, secret string) *Service {
	return &Service{repo: repo, secret: []byte(secret), dummy: HashPassword("not-a-real-password")}
}

type UserInfo struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type Session struct {
	AccessToken  string   `json:"access_token"`
	ExpiresIn    int      `json:"expires_in"`
	User         UserInfo `json:"user"`
	refreshToken string
}

var errBadLogin = httpapi.Unauthorized("The email or password is wrong.")

func (s *Service) Login(ctx context.Context, email, password string) (Session, error) {
	u, err := s.repo.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if errors.Is(err, pgx.ErrNoRows) {
		_, _ = CheckPassword(s.dummy, password) // Same work, so timing does not reveal which emails exist.
		return Session{}, errBadLogin
	}
	if err != nil {
		return Session{}, fmt.Errorf("load user: %w", err)
	}
	ok, err := CheckPassword(u.PasswordHash, password)
	if err != nil {
		return Session{}, err
	}
	if !ok {
		return Session{}, errBadLogin
	}
	if err := s.repo.DeleteExpiredTokens(ctx); err != nil {
		slog.Warn("delete expired refresh tokens", "error", err)
	}
	return s.issue(ctx, u)
}

// Refresh rotates the token. Reusing an old one revokes every session of that user.
func (s *Service) Refresh(ctx context.Context, token string) (Session, error) {
	expired := httpapi.Unauthorized("Please log in again.")
	uid, err := s.repo.ConsumeRefreshToken(ctx, hashToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		old, err := s.repo.GetRefreshToken(ctx, hashToken(token))
		if err == nil && old.RevokedAt != nil && time.Since(*old.RevokedAt) > reuseGrace {
			slog.Warn("refresh token reused, revoking sessions", "user_id", old.UserID)
			if err := s.repo.RevokeUserTokens(ctx, old.UserID); err != nil {
				return Session{}, fmt.Errorf("revoke sessions: %w", err)
			}
		}
		return Session{}, expired
	}
	if err != nil {
		return Session{}, fmt.Errorf("consume refresh token: %w", err)
	}
	u, err := s.repo.GetUserByID(ctx, uid)
	if err != nil {
		return Session{}, fmt.Errorf("load user: %w", err)
	}
	return s.issue(ctx, u)
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if _, err := s.repo.ConsumeRefreshToken(ctx, hashToken(token)); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("revoke refresh token: %w", err)
	}
	return nil
}

func (s *Service) issue(ctx context.Context, u db.User) (Session, error) {
	now := time.Now()
	access, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims{Role: u.Role, RegisteredClaims: jwt.RegisteredClaims{
		Subject: strconv.FormatInt(u.ID, 10), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(AccessTTL)),
	}}).SignedString(s.secret)
	if err != nil {
		return Session{}, fmt.Errorf("sign token: %w", err)
	}
	refresh := rand.Text() + rand.Text()
	if err := s.repo.CreateRefreshToken(ctx, db.CreateRefreshTokenParams{
		UserID: u.ID, TokenHash: hashToken(refresh), ExpiresAt: now.Add(RefreshTTL)}); err != nil {
		return Session{}, fmt.Errorf("save refresh token: %w", err)
	}
	return Session{AccessToken: access, ExpiresIn: int(AccessTTL.Seconds()),
		User: UserInfo{u.ID, u.Email, u.Role}, refreshToken: refresh}, nil
}

type claims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

// Verify checks an access token.
func (s *Service) Verify(token string) (httpapi.User, error) {
	var c claims
	if _, err := jwt.ParseWithClaims(token, &c, func(*jwt.Token) (any, error) { return s.secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithExpirationRequired()); err != nil {
		return httpapi.User{}, fmt.Errorf("verify token: %w", err)
	}
	id, err := strconv.ParseInt(c.Subject, 10, 64)
	if err != nil {
		return httpapi.User{}, fmt.Errorf("token subject: %w", err)
	}
	return httpapi.User{ID: id, Role: c.Role}, nil
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}
