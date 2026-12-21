# Common tasks. CI runs the same targets, so a green `make check` locally
# means a green pipeline.
GO        ?= go
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS   := -s -w -X main.version=$(VERSION) -X github.com/dyprodg/hotline-platform/internal/platform.Version=$(VERSION)
SCENARIOS := $(wildcard scenarios/*.yaml)
COMMANDS  := $(notdir $(wildcard cmd/*))
OUT       := bin

# Code generators, pinned. `go run` fetches them on first use.
BUF                := github.com/bufbuild/buf/cmd/buf@v1.76.0
PROTOC_GEN_GO      := google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.11
PROTOC_GEN_GO_GRPC := google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
PROMTOOL           := github.com/prometheus/prometheus/cmd/promtool@v0.317.0
TOOLS              := $(CURDIR)/$(OUT)/tools

.PHONY: help build test race cover lint vuln scenarios check proto proto-check images up down smoke alerts web web-test

help: ## Show this help
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*## "}{printf "  %-12s %s\n", $$1, $$2}'

build: ## Build every command into bin/
	@for c in $(COMMANDS); do \
	  CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(OUT)/$$c ./cmd/$$c || exit 1; \
	done

test: ## Run unit, contract, plausibility and integration tests
	$(GO) test ./...

race: ## Run tests with the race detector
	$(GO) test -race ./...

cover: ## Write a coverage report to coverage.html
	$(GO) test -coverpkg=./... -coverprofile=coverage.out ./...
	$(GO) tool cover -html=coverage.out -o coverage.html

lint: ## Run golangci-lint
	golangci-lint run ./...

vuln: ## Check dependencies for known vulnerabilities
	govulncheck ./...

scenarios: build ## Run every scenario and check its events against the contract
	@for s in $(SCENARIOS); do \
	  name=$$(basename $$s .yaml); \
	  echo "== $$name"; \
	  ./$(OUT)/hotline-sim run -scenario $$s -out $(OUT)/$$name.ndjson || exit 1; \
	  ./$(OUT)/hotline-sim check -in $(OUT)/$$name.ndjson || exit 1; \
	done

check: lint test scenarios proto-check ## Everything CI checks, except containers and the front end

alerts: ## Evaluate the alert rules against simulated weeks and planted incidents
	GOBIN=$(TOOLS) $(GO) install $(PROMTOOL)
	$(TOOLS)/promtool check config deploy/monitoring/prometheus.yaml
	$(GO) test -count=1 -v -run 'TestAlerts|TestRules|TestChart' ./internal/monitoring/ -args -promtool $(TOOLS)/promtool

web: ## Build the front end into web/dist
	cd web && npm ci --ignore-scripts && npm run build

web-test: web ## Front-end tests: unit, Playwright with axe, Lighthouse budgets
	cd web && npm test && npm run e2e && npm run lighthouse

$(TOOLS)/protoc-gen-go $(TOOLS)/protoc-gen-go-grpc:
	GOBIN=$(TOOLS) $(GO) install $(PROTOC_GEN_GO)
	GOBIN=$(TOOLS) $(GO) install $(PROTOC_GEN_GO_GRPC)

proto: $(TOOLS)/protoc-gen-go $(TOOLS)/protoc-gen-go-grpc ## Lint the gRPC contracts and regenerate Go code
	$(GO) run $(BUF) lint
	PATH="$(TOOLS):$$PATH" $(GO) run $(BUF) generate

proto-check: proto ## Fail if generated code is out of date
	@test -z "$$(git status --porcelain -- gen)" || { git status --short -- gen; echo "generated code is out of date: run make proto and commit"; exit 1; }

images: ## Build one container image per service
	VERSION=$(VERSION) docker buildx bake --load

up: ## Run the platform locally with Docker Compose (after make images)
	VERSION=$(VERSION) docker compose up -d
	@echo "API: http://localhost:8080/api/v1/snapshot"

down: ## Stop the local platform and remove its data
	docker compose down --volumes

smoke: ## Play one scenario through the running stack and check every event arrives
	VERSION=$(VERSION) scripts/smoke-compose.sh outage
