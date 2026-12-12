# Common tasks. Run `make help` for the list.

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/atger/rehearse/internal/version.Version=$(VERSION)
UI_DIST := internal/webui/dist

.PHONY: help build web test lint run dev up down logs clean

help: ## Show this help
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-8s %s\n", $$1, $$2}'

web: ## Build the React UI and copy it into the Go embed folder
	cd web && npm ci && npm run build
	find $(UI_DIST) -mindepth 1 ! -name .gitkeep -delete
	cp -R web/dist/. $(UI_DIST)/

build: web ## Build the rehearse binary into bin/
	go build -ldflags "$(LDFLAGS)" -o bin/rehearse ./cmd/rehearse

test: ## Run Go tests and the UI type check
	go test ./...
	cd web && npm run typecheck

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
	rm -rf bin web/dist
	find $(UI_DIST) -mindepth 1 ! -name .gitkeep -delete
