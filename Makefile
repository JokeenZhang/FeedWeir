.PHONY: dev dev-web build-web build build-linux test test-e2e bench check tidy

VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT := $(shell git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)
BUILD_TIME := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X github.com/feedweir/feedweir/internal/version.Version=$(VERSION) \
	-X github.com/feedweir/feedweir/internal/version.Commit=$(COMMIT) \
	-X github.com/feedweir/feedweir/internal/version.BuildTime=$(BUILD_TIME)

dev:
	FEEDWEIR_DATA_DIR=./data go run ./cmd/feedweir

dev-web:
	cd web && npm run dev

build-web:
	cd web && npm ci && npx tsc --noEmit && npm run build

build: build-web
	CGO_ENABLED=0 go build -trimpath -ldflags="$(LDFLAGS)" -o feedweir ./cmd/feedweir

build-linux: build-web
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="$(LDFLAGS)" -o feedweir-linux-amd64 ./cmd/feedweir

test:
	go test -v ./...

test-e2e:
	cd tests/e2e && npm test

bench:
	go test -bench=. -benchmem -benchtime=5x -run=^$$ ./internal/db ./internal/api

check:
	go vet ./cmd/... ./internal/...
	go test -race -count=1 ./cmd/... ./internal/...
	cd web && npx tsc --noEmit && npm run lint && npm test && npm run build
	cd clients/desktop/src-tauri && cargo test

tidy:
	go mod tidy
