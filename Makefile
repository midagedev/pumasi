# `make` builds ./dist/pumasi for this machine and the builds that `pumasi up`
# copies to the hosts or hosts fetch when they join. All static (CGO off).
GO      ?= go
FLAGS   := -trimpath -ldflags "-s -w"
export CGO_ENABLED = 0

.PHONY: all test ui chaos clean
all:
	$(GO) build $(FLAGS) -o dist/pumasi ./cmd/pumasi
	GOOS=linux GOARCH=amd64 $(GO) build $(FLAGS) -o dist/pumasi-linux-amd64 ./cmd/pumasi
	GOOS=linux GOARCH=arm64 $(GO) build $(FLAGS) -o dist/pumasi-linux-arm64 ./cmd/pumasi
	GOOS=darwin GOARCH=arm64 $(GO) build $(FLAGS) -o dist/pumasi-darwin-arm64 ./cmd/pumasi
	GOOS=darwin GOARCH=amd64 $(GO) build $(FLAGS) -o dist/pumasi-darwin-amd64 ./cmd/pumasi
	GOOS=windows GOARCH=amd64 $(GO) build $(FLAGS) -o dist/pumasi-windows-amd64.exe ./cmd/pumasi

test:
	$(GO) vet ./...
	$(GO) test ./...
	@if command -v node >/dev/null; then node --test internal/controller/webtest/*.test.mjs; else echo "no node: the dashboard's tests (internal/controller/webtest) were not run"; fi
	@if command -v node >/dev/null && [ -d ui/node_modules ]; then npm --prefix ui test --silent && npm --prefix ui run check --silent; else echo "no node or no ui/node_modules: the dashboard page's tests (ui/test) were not run; go test still checks its bundle is built from ui/"; fi

# Builds the dashboard page (ui/, Svelte) into internal/controller/web/app,
# which is committed so that `make` needs Go alone. Needs node; run it after
# any change to ui/ and commit web/app with it (go test fails until you do).
ui:
	npm --prefix ui ci
	npm --prefix ui run build

# Provokes the failures of docs/design.md on real hosts; see scripts/chaos.sh.
chaos: all
	scripts/chaos.sh

clean:
	rm -rf dist
