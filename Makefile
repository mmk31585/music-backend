GO           ?= go
SWAG         ?= $(shell go env GOPATH)/bin/swag
GOOSE        ?= $(shell go env GOPATH)/bin/goose
POSTGRES_URL ?= postgres://ava_user:ava_pass@127.0.0.1:5432/ava_db?sslmode=disable
PORT         ?= 8080

APP_NAME=musicapp
DOCKER_COMPOSE=docker compose --env-file .env -f docker-compose.yml

.PHONY: help swagger docs run api build build-worker build-all migrate-up migrate-down migrate-status migrate dev dev-worker tidy fmt lint lint-go test test-auth-regression test-integration test-coverage cover-html cover-ci lint-frontend infra-up infra-down infra-restart infra-logs docker-up docker-down docker-logs docker-rebuild

help:
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-22s\033[0m %s\n", $$1, $$2}'

# ── Swagger / OpenAPI ──────────────────────────────────────────────
swagger docs: ## Regenerate OpenAPI docs (swagger.json, swagger.yaml, docs.go) with swag
	@command -v $(SWAG) >/dev/null 2>&1 || { echo "swag not found: go install github.com/swaggo/swag/cmd/swag@latest"; exit 1; }
	$(SWAG) init -g cmd/api/main.go -o docs --parseDependency --parseInternal
	@echo "Swagger docs regenerated in docs/"

# ── Run API ─────────────────────────────────────────────────────────
run api: ## Run the API server (go run ./cmd/api)
	PORT=$(PORT) go run ./cmd/api

build: ## Build the API binary
	go build -o bin/api ./cmd/api

build-worker: ## Build the worker binary
	go build -o bin/worker ./cmd/worker

build-all: build build-worker

# ── Migrations ──────────────────────────────────────────────────────
migrate-up: ## Apply pending migrations (goose up)
	@command -v $(GOOSE) >/dev/null 2>&1 || { echo "goose not found: go install github.com/pressly/goose/v3/cmd/goose@latest"; exit 1; }
	POSTGRES_URL="$(POSTGRES_URL)" ./scripts/migrate.sh up

migrate-down: ## Roll back the last migration (goose down)
	POSTGRES_URL="$(POSTGRES_URL)" ./scripts/migrate.sh down

migrate-status: ## Show migration status
	POSTGRES_URL="$(POSTGRES_URL)" ./scripts/migrate.sh status

migrate: migrate-up ## Alias for migrate-up

# ── Dev stack ───────────────────────────────────────────────────────
dev: infra-up migrate run ## Start infra, run migrations, then run the API

dev-worker: infra-up ## Start infra and run the worker
	go run ./cmd/worker

# ── Helpers ─────────────────────────────────────────────────────────
tidy: ## go mod tidy
	go mod tidy

fmt: ## go fmt
	go fmt ./...

lint: ## golangci-lint
	golangci-lint run ./... --timeout 5m

lint-go: ## golangci-lint (alias)
	golangci-lint run ./... --timeout 5m

test: ## go test
	go test ./... -race -count=1

test-auth-regression: ## Run auth regression (characterization) tests
	go test ./internal/modules/auth/ -run TestLegacyAuth -race -count=1

test-home-regression: ## Home regression (initially no-op)
	@echo "empty"

test-integration: ## go test with integration tag
	go test -tags integration -count=1 ./internal/testutil/...

test-coverage: ## go test with coverage
	go test ./... -race -coverprofile=coverage.out -covermode=atomic -count=1

cover-html: test-coverage
	go tool cover -html=coverage.out -o coverage.html
	@echo "Coverage report: file://$(PWD)/coverage.html"

cover-ci: test-coverage
	go tool cover -func=coverage.out | tail -1 | awk '{print $$NF}' | sed 's/%//' | xargs -I{} bash -c 'if [ "{}" \< "30.0" ]; then echo "FAIL: Coverage {}% < 30.0% threshold"; exit 1; else echo "PASS: Coverage {}% >= 30.0%"; fi'

lint-frontend:
	cd frontend && npm run lint

infra-up: ## Start postgres + redis via docker compose
	docker compose --env-file .env -f docker-compose.yml up -d postgres redis

infra-down: ## Stop infra
	docker compose --env-file .env -f docker-compose.yml down

infra-restart:
	$(DOCKER_COMPOSE) down
	$(DOCKER_COMPOSE) up -d postgres redis

infra-logs:
	$(DOCKER_COMPOSE) logs -f

docker-up:
	$(DOCKER_COMPOSE) up -d --build

docker-down:
	$(DOCKER_COMPOSE) down

docker-logs:
	$(DOCKER_COMPOSE) logs -f

docker-rebuild:
	$(DOCKER_COMPOSE) build --no-cache api
	$(DOCKER_COMPOSE) build --no-cache frontend
