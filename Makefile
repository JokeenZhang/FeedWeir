.PHONY: dev dev-web build-web build build-linux test tidy

dev:
	FEEDWEIR_DATA_DIR=./data go run ./cmd/feedweir

dev-web:
	cd web && npm run dev

build-web:
	cd web && npm ci && npx tsc --noEmit && npm run build

build: build-web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o feedweir ./cmd/feedweir

build-linux: build-web
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o feedweir-linux-amd64 ./cmd/feedweir

test:
	go test -v ./...

tidy:
	go mod tidy
