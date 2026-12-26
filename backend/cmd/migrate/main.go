// Command migrate applies the embedded migrations: "go run ./cmd/migrate up" (or down, for one step back).
package main

import (
	"errors"
	"log/slog"
	"os"

	"github.com/rjrajnish/newspulse-ai/backend/internal/config"
	"github.com/rjrajnish/newspulse-ai/backend/internal/platform"
)

func main() {
	platform.SetupLogging("migrate")
	config.LoadDotEnv()
	direction := "up"
	if len(os.Args) > 1 {
		direction = os.Args[1]
	}
	url := os.Getenv("DATABASE_URL")
	err := errors.New("DATABASE_URL is required")
	if url != "" {
		err = platform.Migrate(url, direction)
	}
	if err != nil {
		slog.Error("migration failed", "error", err)
		os.Exit(1)
	}
	slog.Info("migrations applied", "direction", direction)
}
