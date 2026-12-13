.PHONY: deps generate build test lint check dev package clean

BINARY := bin/big-boi
ISLANDS_OUT := internal/render/assets/app.js
SITE_CSS_OUT := internal/render/assets/site.css
STUDIO_DIST_OUT := internal/server/studiodist

deps:
	@command -v brew >/dev/null 2>&1 && brew bundle --no-upgrade || true
	pnpm install --frozen-lockfile
	go mod download

generate:
	pnpm --filter @big-boi/studio build
	rm -rf $(STUDIO_DIST_OUT)
	mkdir -p $(STUDIO_DIST_OUT)
	touch $(STUDIO_DIST_OUT)/.gitkeep
	cp -R packages/studio/dist/. $(STUDIO_DIST_OUT)/
	mkdir -p internal/render/assets
	pnpm --filter @big-boi/islands build
	pnpm --filter @big-boi/islands exec tailwindcss -i ../internal/render/styles/site.css -o ../$(SITE_CSS_OUT) --minify
	go run ./cmd/gen-changelog --out internal/render/data/changelogs.json
	go tool templ generate

build: generate
	CGO_ENABLED=0 go build -trimpath -o $(BINARY) ./cmd/big-boi

test: generate
	go test -race ./...
	pnpm test

lint:
	golangci-lint run ./...
	pnpm fmt:check
	pnpm lint
	pnpm typecheck

check: generate
	go test -race ./...
	golangci-lint run ./...
	pnpm check
	pnpm build
	pnpm --filter @big-boi/infra exec cdk synth --quiet
	pnpm --filter @big-boi/infra exec cdk synth --quiet -c stage=prod -c attachCustomDomains=true -c domain=example.com -c hostedZoneId=ZEXAMPLE123456 -c account=111111111111

dev: generate
	go run ./cmd/big-boi serve --local

package:
	node scripts/package-plugin-release.mjs --version ci-local

clean:
	rm -rf bin dist-release $(STUDIO_DIST_OUT)/* $(ISLANDS_OUT) $(SITE_CSS_OUT)
