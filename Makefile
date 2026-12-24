# `make` builds ./dist/pumasi for this machine and the builds hosts fetch from
# the hub when they join. All static (CGO off).
GO      ?= go
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo source)
FLAGS   := -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$(VERSION)"
export CGO_ENABLED = 0

.PHONY: all install package test clean
all:
	$(GO) build $(FLAGS) -o dist/pumasi ./cmd/pumasi
	GOOS=linux GOARCH=amd64 $(GO) build $(FLAGS) -o dist/pumasi-linux-amd64 ./cmd/pumasi
	GOOS=linux GOARCH=arm64 $(GO) build $(FLAGS) -o dist/pumasi-linux-arm64 ./cmd/pumasi
	GOOS=darwin GOARCH=arm64 $(GO) build $(FLAGS) -o dist/pumasi-darwin-arm64 ./cmd/pumasi
	GOOS=darwin GOARCH=amd64 $(GO) build $(FLAGS) -o dist/pumasi-darwin-amd64 ./cmd/pumasi

# The hub runs from a copy, so that a build in this tree does not swap it, and
# hosts fetch their builds from beside it.
BIN ?= $(HOME)/.local/share/pumasi/bin
install: all
	mkdir -p $(BIN) $(HOME)/.local/bin
	for f in dist/pumasi dist/pumasi-*-*; do cp $$f $(BIN)/.new && mv -f $(BIN)/.new $(BIN)/$${f#dist/} || exit; done
	ln -sf $(BIN)/pumasi $(HOME)/.local/bin/pumasi
	$(BIN)/pumasi skill update

# What a release has: every build in one archive, since the hub hands them to its hosts.
package: all
	COPYFILE_DISABLE=1 tar --no-xattrs -czf dist/pumasi.tar.gz -C dist pumasi-linux-amd64 pumasi-linux-arm64 pumasi-darwin-arm64 pumasi-darwin-amd64 -C .. LICENSE
	cd dist && (sha256sum pumasi.tar.gz 2>/dev/null || shasum -a 256 pumasi.tar.gz) > pumasi.tar.gz.sha256

test:
	test -z "$$(gofmt -l cmd internal)" || { gofmt -l cmd internal; exit 1; }
	$(GO) vet ./...
	$(GO) test ./...

clean:
	rm -rf dist
