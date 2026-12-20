SHELL := /bin/bash
.DEFAULT_GOAL := help

GO ?= go
TEMPL ?= $(shell command -v templ 2>/dev/null || echo $(HOME)/go/bin/templ)
SQLC ?= $(shell command -v sqlc 2>/dev/null || echo $(HOME)/go/bin/sqlc)
GOLANGCI_LINT ?= $(shell command -v golangci-lint 2>/dev/null || echo $(HOME)/go/bin/golangci-lint)
COMPOSE ?= docker compose
VERSION ?= dev
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
LDFLAGS := -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT)

# Export .env so local targets use the same configuration as compose.
ifneq (,$(wildcard .env))
include .env
export
endif

.PHONY: help env db-up db-down migrate dev build test test-integration test-race \
        fmt fmt-check vet lint vuln generate check up down logs clean

help: ## Show available targets
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-18s %s\n", $$1, $$2}'

env: ## Generate .env from .env.example with random secrets
	@./scripts/gen-env.sh

db-up: ## Start a disposable local PostgreSQL on 127.0.0.1:55432
	@test -f .env || { echo "run 'make env' first" >&2; exit 1; }
	@docker rm -f flowguard-dev-db >/dev/null 2>&1 || true
	@docker run -d --name flowguard-dev-db \
	  -e POSTGRES_USER=flowguard \
	  -e POSTGRES_PASSWORD="$(POSTGRES_PASSWORD)" \
	  -e POSTGRES_DB=flowguard \
	  -p 127.0.0.1:55432:5432 \
	  postgres:17-alpine >/dev/null
	@echo "waiting for PostgreSQL..."
	@for i in $$(seq 1 60); do \
	  if docker exec flowguard-dev-db pg_isready -U flowguard -d flowguard >/dev/null 2>&1; then \
	    echo "PostgreSQL ready on 127.0.0.1:55432"; exit 0; \
	  fi; sleep 0.5; \
	done; \
	echo "PostgreSQL did not become ready" >&2; \
	docker logs --tail 50 flowguard-dev-db >&2; exit 1

db-down: ## Remove the local development PostgreSQL container
	@docker rm -f flowguard-dev-db >/dev/null 2>&1 || true

migrate: ## Apply embedded migrations to the local database
	@test -f .env || { echo "run 'make env' first" >&2; exit 1; }
	$(GO) run ./cmd/flowguard migrate up

dev: ## Run FlowGuard locally against the development database
	@test -f .env || { echo "run 'make env' first" >&2; exit 1; }
	$(GO) run ./cmd/flowguard serve

build: ## Compile the flowguard binary into bin/
	@mkdir -p bin
	$(GO) build -trimpath -ldflags="$(LDFLAGS)" -o bin/flowguard ./cmd/flowguard

test: ## Run unit tests
	$(GO) test ./...

test-integration: ## Run PostgreSQL integration tests in a disposable container
	@./scripts/test-integration.sh

test-race: ## Run unit tests with -race, then integration tests
	$(GO) test -race ./...
	@./scripts/test-integration.sh

fmt: ## Format Go source
	gofmt -w cmd internal migrations web

fmt-check: ## Fail if Go source is not formatted
	@out=$$(gofmt -l cmd internal migrations web); \
	if [ -n "$$out" ]; then echo "Unformatted files:" >&2; echo "$$out" >&2; echo "Run: make fmt" >&2; exit 1; fi

vet: ## Run go vet
	$(GO) vet ./...

lint: fmt-check vet ## Run formatting, go vet and golangci-lint
	@test -x "$(GOLANGCI_LINT)" || { echo "golangci-lint not found; see https://golangci-lint.run" >&2; exit 1; }
	$(GOLANGCI_LINT) run

vuln: ## Run govulncheck
	$(GO) run golang.org/x/vuln/cmd/govulncheck@latest ./...

generate: ## Regenerate templ components and sqlc code
	@test -x "$(TEMPL)" || { echo "templ not found; go install github.com/a-h/templ/cmd/templ@v0.3.1118" >&2; exit 1; }
	$(TEMPL) generate
	$(SQLC) generate

check: fmt-check vet lint test test-integration ## Full local gate sequence

up: ## Build and start the full stack with Docker Compose
	@test -f .env || { echo "run 'make env' first" >&2; exit 1; }
	$(COMPOSE) --env-file .env -f deploy/docker-compose.yml up -d --build

down: ## Stop the compose stack
	$(COMPOSE) --env-file .env -f deploy/docker-compose.yml down

logs: ## Follow application logs from the compose stack
	$(COMPOSE) --env-file .env -f deploy/docker-compose.yml logs -f --tail=100 app

clean: ## Remove build artefacts
	rm -rf bin dist coverage.out coverage.html
