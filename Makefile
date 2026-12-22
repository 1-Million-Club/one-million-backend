.PHONY: build test test-short lint fmt vet tidy check migrate-up migrate-down migrate-status docker-up docker-down run docker-api docker-reset clean help api-gen api-lint api-check api-dart

# ─── Variables ────────────────────────────────────────────────────────────────

GO        := go
BUILD_DIR := bin
CLI       := onemc
# Use the compose plugin if present, else the standalone docker-compose.
COMPOSE   := $(shell docker compose version >/dev/null 2>&1 && echo "docker compose" || echo docker-compose)

# Load .env for local runs if it exists.
ifneq (,$(wildcard .env))
include .env
export
endif

# ─── Build ────────────────────────────────────────────────────────────────────

build: ## Build the onemc command
	$(GO) build -ldflags "-s -w" -o $(BUILD_DIR)/$(CLI) ./cmd/onemc

run: build ## Run the API locally (needs `make docker-up` and .env)
	./$(BUILD_DIR)/$(CLI) serve

# ─── API contract ─────────────────────────────────────────────────────────────

DART_OUT ?= ../onemc_api_dart

api-gen: ## Regenerate Go server code from api/*.yaml
	$(GO) tool oapi-codegen -config api/app.cfg.yaml api/app.yaml
	$(GO) tool oapi-codegen -config api/admin.cfg.yaml api/admin.yaml

api-lint: ## Lint the OpenAPI specs
	npx --yes @redocly/cli@latest lint api/app.yaml api/admin.yaml

api-check: api-gen ## Fail if generated code is out of date with the specs
	git diff --exit-code -- internal/api

api-dart: ## Generate the Dart client into DART_OUT (needs Java)
	npx --yes @openapitools/openapi-generator-cli@latest generate -i api/app.yaml -g dart-dio \
	  -o $(DART_OUT) --additional-properties=pubName=onemc_api
	cd $(DART_OUT) && dart pub get && dart run build_runner build --delete-conflicting-outputs

# ─── Code Quality ─────────────────────────────────────────────────────────────

test: ## Run all tests (integration tests need `make docker-up`)
	$(GO) test ./... -race -count=1

test-short: ## Run unit tests only
	$(GO) test ./... -race -count=1 -short

lint: ## Run golangci-lint
	golangci-lint run ./...

fmt: ## Format all Go files
	$(GO) fmt ./...

vet: ## Run go vet
	$(GO) vet ./...

tidy: ## Tidy and verify module dependencies
	$(GO) mod tidy
	$(GO) mod verify

check: fmt vet lint test ## Format, vet, lint and test

# ─── Database ─────────────────────────────────────────────────────────────────

migrate-up: build ## Apply all pending migrations
	./$(BUILD_DIR)/$(CLI) migrate up

migrate-down: build ## Roll back the last migration
	./$(BUILD_DIR)/$(CLI) migrate down

migrate-status: build ## Show which migrations have run
	./$(BUILD_DIR)/$(CLI) migrate status

# ─── Docker ───────────────────────────────────────────────────────────────────

docker-up: ## Start local Postgres 18
	$(COMPOSE) up -d --wait

docker-api: ## Build and run the API container next to Postgres
	$(COMPOSE) --profile api up -d --build

docker-down: ## Stop local services
	$(COMPOSE) --profile api down

docker-reset: ## Stop services, delete volumes, start fresh
	$(COMPOSE) down -v
	$(COMPOSE) up -d --wait

# ─── Utilities ────────────────────────────────────────────────────────────────

clean: ## Remove build artifacts
	rm -rf $(BUILD_DIR) coverage.out coverage.html

help: ## Show this help
	@grep -hE '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-16s\033[0m %s\n", $$1, $$2}'

.DEFAULT_GOAL := help
