# The Go programs read .env themselves, so every target is a plain command that also works without make.
.PHONY: migrate api worker web test lint eval sqlc

migrate:
	cd backend && go run ./cmd/migrate up
api:
	cd backend && go run ./cmd/api
worker:
	cd backend && go run ./cmd/worker
web:
	cd frontend && npm run dev
test:
	cd backend && go test -race ./...
	cd frontend && npm test
lint:
	cd backend && go vet ./... && staticcheck ./...
	cd frontend && npm run lint && npm run typecheck
eval:
	cd backend && go run ./cmd/eval
sqlc:
	cd backend && sqlc generate
