# atlas — build helpers.
#   make build   → dist/atlas (universal macOS binary, frontend embedded) — the public build
#   make linux   → dist/atlas-linux-amd64, dist/atlas-linux-arm64
#   make test    → go vet + go test + frontend typecheck/lint (public build)
#   make check-public → the public binary carries no Witems·punisher code or routes
#   make build/web install web/ deps through scripts/web-deps.sh: skipped when node_modules matches
#     package-lock.json, and stopped (node_modules untouched) when an install needs NODE_AUTH_TOKEN and has none.
#   make release-check → checks .goreleaser.yaml and the Homebrew formula template (docs/RELEASE.md)
# a tagged build says its tag (atlas v0.5.0); an untagged one says so (atlas dev-1a2b3c4) instead of a bare hash
VERSION ?= $(shell git describe --tags --dirty 2>/dev/null || echo dev-$$(git rev-parse --short HEAD 2>/dev/null || echo local))
LDFLAGS := -s -w -X main.version=$(VERSION)
# Go build tags: empty is the public build (the in-house packages are not in this repository).
TAGS ?=
GOTAGS := $(if $(TAGS),-tags $(TAGS))
# The web build that matches TAGS (web/package.json).
WEB_SCRIPT := $(if $(TAGS),build:internal,build)
WEBUI_DIST := internal/webui/dist

.PHONY: build web go-darwin go-linux linux test check-public clean run release-check

build: web go-darwin

web:
	scripts/web-deps.sh '$(or $(MAKECMDGOALS),build)'
	find $(WEBUI_DIST) -mindepth 1 ! -name .gitkeep -delete
	cd web && npm run $(WEB_SCRIPT)

# Pure Go (modernc SQLite, no CGO) so both architectures cross-compile anywhere.
go-darwin:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath $(GOTAGS) -ldflags '$(LDFLAGS)' -o dist/atlas-darwin-arm64 ./cmd/atlas
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath $(GOTAGS) -ldflags '$(LDFLAGS)' -o dist/atlas-darwin-amd64 ./cmd/atlas
	lipo -create -output dist/atlas dist/atlas-darwin-arm64 dist/atlas-darwin-amd64
	@lipo -info dist/atlas
	@ls -lh dist/atlas

go-linux:
	mkdir -p dist
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath $(GOTAGS) -ldflags '$(LDFLAGS)' -o dist/atlas-linux-amd64 ./cmd/atlas
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath $(GOTAGS) -ldflags '$(LDFLAGS)' -o dist/atlas-linux-arm64 ./cmd/atlas
	@ls -lh dist/atlas-linux-*

linux: web go-linux

# ATLAS_LLM_PROVIDER* and ATLAS_OUTPUT_LANG beat the workspace settings tests set up: run without them.
test:
	go vet $(GOTAGS) ./...
	env $$(env | sed -n -e 's/^\(ATLAS_LLM_PROVIDER[A-Z0-9_]*\)=.*/-u \1/p' -e 's/^\(ATLAS_OUTPUT_LANG\)=.*/-u \1/p') go test $(GOTAGS) ./...
	cd web && npm run typecheck && npm run lint && npm test

check-public:
	scripts/check-public-build.sh

run:
	go run $(GOTAGS) ./cmd/atlas

release-check:
	scripts/check-release.sh

clean:
	@[ ! -d dist ] || find dist -mindepth 1 -delete
	find $(WEBUI_DIST) -mindepth 1 ! -name .gitkeep -delete
