GO ?= go

# Release number from the Git tag: 26.12.0-rc.1 on the tag, 26.12.0+14 after 14 more commits.
VERSION := $(shell git describe --tags --match '[0-9]*' 2>/dev/null | sed -E 's/-([0-9]+)-g[0-9a-f]+$$/+\1/')

# Where the files of this release will be available; used by install.sh and the invites.
URL ?=

.PHONY: all build web test lab installer release
.NOTPARALLEL: # the program embeds the panel, so with "make -j" it must still wait for it

all: web build

build:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags='-s -w -X hostweave/internal/version.number=$(VERSION) -X hostweave/internal/version.url=$(URL)' -o dist/hostweave ./cmd/hostweave

release: all installer

installer: build
	test -n "$(URL)"
	cp dist/hostweave dist/hostweave-linux-amd64
	sed -e 's|@URL@|$(URL)|' -e "s|@SHA256@|$$(shasum -a 256 dist/hostweave | cut -d' ' -f1)|" install.sh > dist/install.sh

web:
	cd web && npm ci && npm run build

test:
	test -z "$$(gofmt -l cmd internal web/embed.go)"
	GOOS=linux $(GO) vet ./...
	LC_ALL=C $(GO) test -race ./...

# Installs the program on four hosts made of Incus containers and tries it there, see test/lab.sh. Runs on this
# machine, or elsewhere with LAB="ssh root@lab.example.com". The hosts get the files at the address in URL.
LAB ?= sudo
lab: URL = file:///root/new
lab: installer
	rm -rf dist/hw-lab && mkdir dist/hw-lab
	cp test/lab.sh dist/hostweave-linux-amd64 dist/install.sh dist/hw-lab/
	tar --no-xattrs -C dist -cz hw-lab | $(LAB) tar -C /var/tmp -xz
	$(LAB) env KEEP=$(KEEP) FROM=$(FROM) bash /var/tmp/hw-lab/lab.sh
