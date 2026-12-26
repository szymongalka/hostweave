GO ?= go

# Release number from the Git tag: 26.12.0-rc.1 on the tag, 26.12.0+14 after 14 more commits.
VERSION := $(shell git describe --tags --match '[0-9]*' 2>/dev/null | sed -E 's/-([0-9]+)-g[0-9a-f]+$$/+\1/')

# Where the files of this release will be available; used by install.sh and the invites.
URL ?=

.PHONY: all build web test release

all: web build

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags='-s -w -X hostweave/internal/version.number=$(VERSION) -X hostweave/internal/version.url=$(URL)' -o dist/hostweave ./cmd/hostweave

release: all
	test -n "$(URL)"
	cp dist/hostweave dist/hostweave-linux-amd64
	sed -e 's|@URL@|$(URL)|' -e "s|@SHA256@|$$(shasum -a 256 dist/hostweave | cut -d' ' -f1)|" install.sh > dist/install.sh

web:
	cd web && npm ci && npm run build

test:
	test -z "$$(gofmt -l cmd internal web/embed.go)"
	GOOS=linux $(GO) vet ./...
	LC_ALL=C $(GO) test -race ./...
