# `make` builds ./dist/pumasi for this machine and the builds hosts fetch from
# the hub when they join. All static (CGO off).
GO      ?= go
FLAGS   := -trimpath -ldflags "-s -w"
export CGO_ENABLED = 0

.PHONY: all install test clean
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
	for f in dist/*; do cp $$f $(BIN)/.new && mv -f $(BIN)/.new $(BIN)/$${f#dist/} || exit; done
	ln -sf $(BIN)/pumasi $(HOME)/.local/bin/pumasi
	$(BIN)/pumasi skill update

test:
	$(GO) vet ./...
	$(GO) test ./...

clean:
	rm -rf dist
