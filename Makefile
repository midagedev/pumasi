# `make` builds ./dist/pumasi for this machine and the builds hosts fetch from
# the hub when they join. All static (CGO off).
GO      ?= go
FLAGS   := -trimpath -ldflags "-s -w"
export CGO_ENABLED = 0

.PHONY: all test clean
all:
	$(GO) build $(FLAGS) -o dist/pumasi ./cmd/pumasi
	GOOS=linux GOARCH=amd64 $(GO) build $(FLAGS) -o dist/pumasi-linux-amd64 ./cmd/pumasi
	GOOS=linux GOARCH=arm64 $(GO) build $(FLAGS) -o dist/pumasi-linux-arm64 ./cmd/pumasi
	GOOS=darwin GOARCH=arm64 $(GO) build $(FLAGS) -o dist/pumasi-darwin-arm64 ./cmd/pumasi
	GOOS=darwin GOARCH=amd64 $(GO) build $(FLAGS) -o dist/pumasi-darwin-amd64 ./cmd/pumasi

test:
	$(GO) vet ./...
	$(GO) test ./...

clean:
	rm -rf dist
