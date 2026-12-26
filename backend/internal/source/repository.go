package source

import "github.com/rjrajnish/newspulse-ai/backend/internal/platform/db"

// Repository exposes the generated queries in queries/sources.sql.
type Repository struct{ *db.Queries }

func NewRepository(q *db.Queries) *Repository { return &Repository{q} }
