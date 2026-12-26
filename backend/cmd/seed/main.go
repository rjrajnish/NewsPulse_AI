// Command seed creates the first users and, with -demo, a small fictional news archive.
//
//	go run ./cmd/seed -email admin@example.com -role admin     (reads SEED_PASSWORD, or generates one)
//	go run ./cmd/seed -demo
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/rjrajnish/newspulse-ai/backend/evals"
	"github.com/rjrajnish/newspulse-ai/backend/internal/article"
	"github.com/rjrajnish/newspulse-ai/backend/internal/auth"
	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/ingest"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"
)

func main() {
	email := flag.String("email", "", "create this user, or reset the password and role if it exists")
	role := flag.String("role", "editor", "editor or admin")
	demo := flag.Bool("demo", false, "add fictional demo articles")
	ifEmpty := flag.Bool("if-empty", false, "do nothing when any user already exists")
	flag.Parse()
	if err := run(*email, *role, *demo, *ifEmpty); err != nil {
		slog.Error("seed failed", "error", err)
		os.Exit(1)
	}
}

func run(email, role string, demo, ifEmpty bool) error {
	if email == "" && !demo {
		return errors.New("use -email and/or -demo")
	}
	if role != "editor" && role != "admin" {
		return errors.New("role must be editor or admin")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	config.LoadDotEnv()
	pool, err := platform.OpenPostgres(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer pool.Close()
	q := db.New(pool)
	if ifEmpty {
		users, err := q.ListUsersWithUsage(ctx)
		if err != nil {
			return fmt.Errorf("list users: %w", err)
		}
		if len(users) > 0 {
			return nil
		}
	}
	if email != "" {
		password := os.Getenv("SEED_PASSWORD")
		generated := password == ""
		if generated {
			password = rand.Text()
		}
		if len(password) < 10 {
			return errors.New("SEED_PASSWORD must have at least 10 characters")
		}
		u, err := q.UpsertUser(ctx, db.UpsertUserParams{Email: strings.ToLower(strings.TrimSpace(email)), PasswordHash: auth.HashPassword(password), Role: role})
		if err != nil {
			return fmt.Errorf("save user: %w", err)
		}
		if err := q.RevokeUserTokens(ctx, u.ID); err != nil {
			return fmt.Errorf("revoke old sessions: %w", err)
		}
		fmt.Printf("user %s (%s) is ready\n", u.Email, u.Role)
		if generated {
			fmt.Printf("password: %s\n", password)
		}
	}
	if !demo {
		return nil
	}
	rdb, err := platform.OpenRedis(ctx, os.Getenv("REDIS_URL"))
	if err != nil {
		return err
	}
	defer rdb.Close()
	corpus, err := evals.Corpus()
	if err != nil {
		return err
	}
	articles := article.NewRepository(q)
	added := 0
	for i, a := range corpus {
		// Inactive, so the scheduler never tries to fetch the reserved example domain.
		src, err := q.EnsureSource(ctx, db.EnsureSourceParams{Name: a.Publisher, Language: "en", IsActive: false,
			FeedUrl: "https://demo.example/" + strings.ReplaceAll(strings.ToLower(a.Publisher), " ", "-") + ".xml"})
		if err != nil {
			return fmt.Errorf("save source: %w", err)
		}
		id, isNew, err := articles.Insert(ctx, a.Row(src, time.Now().Add(-time.Duration(i)*time.Minute)))
		if err != nil {
			return err
		}
		if !isNew {
			continue
		}
		added++
		if err := ingest.Publish(ctx, rdb, id); err != nil {
			slog.Warn("the sweeper will pick this article up in about 5 minutes", "error", err)
		}
	}
	fmt.Printf("added %d demo articles; the worker will index them\n", added)
	return nil
}
