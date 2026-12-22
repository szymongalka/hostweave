GO ?= go

.PHONY: all build web test

all: web build

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags='-s -w' -o dist/hostweave ./cmd/hostweave

web:
	cd web && npm ci && npm run build

test:
	test -z "$$(gofmt -l cmd internal web/embed.go)"
	GOOS=linux $(GO) vet ./...
	$(GO) test -race ./...
