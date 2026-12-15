# Prova developer tasks. Run `make help`.
GOBIN ?= $(shell go env GOPATH)/bin
BUF   := $(GOBIN)/buf

.PHONY: help tools generate lint test test-integration e2e breaking build web up down logs seed dev check-generated

# Shown on /healthz and in the UI; Docker builds take it as --build-arg VERSION.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

help: ## Show targets
	@grep -E '^[a-z-]+:.*##' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

tools: ## Install code generators (buf, protoc-gen-go, protoc-gen-connect-go, protoc-gen-es)
	go install github.com/bufbuild/buf/cmd/buf@v1.50.0
	go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.6
	go install connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.18.1
	cd tools && npm ci --no-audit --no-fund

generate: ## Regenerate Go and TypeScript code from proto/
	PATH="$(GOBIN):$$PATH" $(BUF) generate

lint: ## Lint protos, vet Go, type-check the web app
	PATH="$(GOBIN):$$PATH" $(BUF) lint
	go vet ./...
	test -z "$$(gofmt -l cmd pkg web/embed.go)"
	cd web && npx tsc --noEmit

test: ## Run Go unit tests
	go test ./...

test-integration: ## Go tests incl. database-backed ones (needs postgres on localhost:5432)
	PROVA_TEST_POSTGRES_URL=$${PROVA_TEST_POSTGRES_URL:-postgres://prova:prova@localhost:5432/prova?sslmode=disable} \
	go test -count=1 ./...

e2e: ## Simulate an agent end to end against a deployment: make e2e PROVA_URL=https://... PR=owner/repo#1 (needs PROVA_TOKEN)
	go run ./cmd/e2e -pr "$(PR)" -commit "$(shell git rev-parse HEAD)" -out e2e-report.json

breaking: ## Check protos for wire-incompatible changes against main
	PATH="$(GOBIN):$$PATH" $(BUF) breaking --against '.git#branch=main'

build: web ## Build all Go binaries into ./bin (with the web UI embedded in api)
	CGO_ENABLED=0 go build -ldflags="-X github.com/nomukaiki/prova-observer/pkg/buildinfo.Version=$(VERSION)" -o bin/ ./cmd/...

web: ## Build the web UI into web/dist
	cd web && npm ci --no-audit --no-fund && npm run build
	touch web/dist/.gitkeep

check-generated: generate ## Fail if generated code is out of date
	git diff --exit-code -- gen web/src/gen

.env:
	cp .env.example .env
	sed -i.bak -e "s/^PROVA_SIGNING_KEY=$$/PROVA_SIGNING_KEY=$$(openssl rand -hex 32)/" \
		-e "s/^PROVA_MCP_CLIENT_SECRET=$$/PROVA_MCP_CLIENT_SECRET=$$(openssl rand -hex 32)/" .env && rm -f .env.bak
	@echo "Created .env with fresh secrets"

up: .env ## Start the stack with Docker Compose (http://localhost:8080)
	PROVA_VERSION=$${PROVA_VERSION:-$(VERSION)} docker compose up -d --build

down: ## Stop the stack (data volumes are kept)
	docker compose down

logs: ## Follow service logs
	docker compose logs -f api mcp worker

seed: ## Load demo data and print an agent token: make seed AGENT=Claude
	docker compose run --rm seed -agent "$${AGENT:-Claude}"

dev: ## Run api + mcp + worker locally against postgres on localhost (open mode)
	@test -f .env || $(MAKE) .env
	set -a && . ./.env && set +a && export PROVA_POSTGRES_URL=$${PROVA_POSTGRES_URL:-postgres://prova:prova@localhost:5432/prova?sslmode=disable} && \
	go run ./cmd/migrate && (go run ./cmd/mcp & go run ./cmd/worker & PROVA_WEB_DIR=web/dist go run ./cmd/api; kill 0)
