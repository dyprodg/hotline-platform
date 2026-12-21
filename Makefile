# Common tasks. CI runs the same targets, so a green `make check` locally
# means a green pipeline.
GO        ?= go
VERSION   ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS   := -s -w -X main.version=$(VERSION)
SCENARIOS := $(wildcard scenarios/*.yaml)
OUT       := bin

.PHONY: help build test race cover lint vuln scenarios check docker

help: ## Show this help
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*## "}{printf "  %-10s %s\n", $$1, $$2}'

build: ## Build the simulator into bin/
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags="$(LDFLAGS)" -o $(OUT)/hotline-sim ./cmd/hotline-sim

test: ## Run unit, contract and plausibility tests
	$(GO) test ./...

race: ## Run tests with the race detector
	$(GO) test -race ./...

cover: ## Write a coverage report to coverage.html
	$(GO) test -coverprofile=coverage.out ./...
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

check: lint test scenarios ## Everything CI checks

docker: ## Build the container image
	docker build --build-arg VERSION=$(VERSION) -t hotline-sim:$(VERSION) .
