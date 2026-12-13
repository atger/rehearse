# Common tasks. Run `make help` for the list.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/atger/rehearse/internal/version.Version=$(VERSION)
UI_DIST := internal/webui/dist
WIN_AGENT := sandbox/windows/oem/agent

.PHONY: help build web sandbox-agent windows-agent test lint run dev up down logs clean

help: ## Show this help
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-14s %s\n", $$1, $$2}'

web: ## Build the React UI and copy it into the Go embed folder
	cd web && npm ci && npm run build
	find $(UI_DIST) -mindepth 1 ! -name .gitkeep -delete
	cp -R web/dist/. $(UI_DIST)/

sandbox-agent: ## Build the sandbox agent (TypeScript)
	cd sandbox/agent && npm ci && npm run build

windows-agent: sandbox-agent ## Stage the sandbox agent for the Windows VM (docs/windows.md)
	rm -rf $(WIN_AGENT) && mkdir -p $(WIN_AGENT)
	cp -R sandbox/agent/dist sandbox/agent/package.json sandbox/agent/package-lock.json sandbox/agent/windows.ps1 $(WIN_AGENT)/
	cd $(WIN_AGENT) && npm ci --omit=dev --ignore-scripts

build: web ## Build the rehearse binary into bin/
	go build -ldflags "$(LDFLAGS)" -o bin/rehearse ./cmd/rehearse

test: ## Run Go tests, the UI type check and the sandbox agent build
	go test ./...
	cd web && npm run typecheck
	cd sandbox/agent && npm run build

lint: ## Check formatting and vet
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
	go vet ./...

run: ## Run the server locally (without Docker) on :8080
	go run ./cmd/rehearse serve

dev: ## Run the UI dev server on :5173 (start `make run` in another terminal)
	cd web && npm run dev

up: ## Start rehearse with Docker Compose
	docker compose up -d --build

down: ## Stop rehearse
	docker compose down

logs: ## Follow the app logs
	docker compose logs -f app

clean: ## Remove build output
	rm -rf bin web/dist sandbox/agent/dist $(WIN_AGENT)
	find $(UI_DIST) -mindepth 1 ! -name .gitkeep -delete
