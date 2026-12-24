GO ?= go

# Release number from the Git tag: 26.12.0-rc.1 on the tag, 26.12.0+14 after 14 more commits.
VERSION := $(shell git describe --tags --match '[0-9]*' 2>/dev/null | sed -E 's/-([0-9]+)-g[0-9a-f]+$$/+\1/')

.PHONY: all build web test

all: web build

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags='-s -w -X hostweave/internal/version.number=$(VERSION)' -o dist/hostweave ./cmd/hostweave

web:
	cd web && npm ci && npm run build

test:
	test -z "$$(gofmt -l cmd internal web/embed.go)"
	GOOS=linux $(GO) vet ./...
	LC_ALL=C $(GO) test -race ./...
