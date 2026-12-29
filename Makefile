.PHONY: dev build migrate js js-watch css css-watch vet test test-short assets budget vendor rebuild docker-up docker-down dev-docker dev-docker-down smoke demo

# Stamped into the binary and shown in the UI. Falls back to the literal in
# internal/version when git has no tag to describe.
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//')
LDFLAGS  := -X github.com/allmend/docket/internal/version.Version=$(VERSION)

vendor:
	node scripts/vendor.js

assets: vendor
	npx tailwindcss -i static/src/app.css -o static/dist/app.css --minify
	npx esbuild static/src/board.js static/src/editor.js --bundle --outdir=static/dist --minify

rebuild: assets vet build

dev:
	go run ./cmd/serve --mode=all

# Run Docket on sample data, in its own database (docket_demo) that is rebuilt
# every time. Needs `make docker-up`. Sign in as admin with DEMO_PASSWORD.
DEMO_PASSWORD ?= docket-demo-data
DEMO_DB := postgres://docket:docket@localhost:5432/docket_demo?sslmode=disable
demo:
	docker compose -f docker/docker-compose.yml exec -T postgres psql -q -U docket \
		-c 'DROP DATABASE IF EXISTS docket_demo WITH (FORCE)' -c 'CREATE DATABASE docket_demo'
	DATABASE_URL='$(DEMO_DB)' SEED_PASSWORD='$(DEMO_PASSWORD)' go run ./cmd/serve seed-demo
	DATABASE_URL='$(DEMO_DB)' go run ./cmd/serve --mode=all

build:
	go build -ldflags="$(LDFLAGS)" -o docket ./cmd/serve

migrate:
	go run ./cmd/serve --migrate-only

js:
	npx esbuild static/src/board.js static/src/editor.js --bundle --outdir=static/dist --minify

js-watch:
	npx esbuild static/src/board.js static/src/editor.js --bundle --outdir=static/dist --watch

css:
	npx tailwindcss -i static/src/app.css -o static/dist/app.css --minify

css-watch:
	npx tailwindcss -i static/src/app.css -o static/dist/app.css --watch

vet:
	go vet ./...
	@test -z "$$(gofmt -l cmd internal)" || { echo "gofmt needed:"; gofmt -l cmd internal; exit 1; }

test:
	go test ./...

# Fast inner loop — skips store integration tests (no Docker/Postgres needed).
test-short:
	go test -short ./...

docker-up:
	docker compose -f docker/docker-compose.yml up -d

docker-down:
	docker compose -f docker/docker-compose.yml down

dev-docker:
	docker compose -f docker/docker-compose.dev.yml up --build

dev-docker-down:
	docker compose -f docker/docker-compose.dev.yml down

# Gzipped asset size gate, also run in CI.
budget:
	sh scripts/budget.sh

# Build the release image and start it against a throwaway Postgres, as the
# release workflow does before publishing.
smoke:
	docker build -f docker/Dockerfile -t docket:smoke .
	sh scripts/smoke.sh docket:smoke
