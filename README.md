# Big Boi v2

Personal website, digital garden, portfolio & US Letter resume engine, bookmark curator, and Fleet-integrated second brain.

## Architecture

- **Private Realm (Fleet Lighthouse plugin):** Single Go binary (`cmd/big-boi`) serving an embedded React Studio SPA (`packages/studio`), Streamable HTTP MCP server (`/mcp`), Obsidian markdown sync, Bluesky/X social pollers, and Typst single-page US Letter resume packer. Data is validated by JSON Schema Draft 2020-12 (`fleet-plugin/schemas/*.schema.json`) and persisted in Fleet's Plugin Store (`~/.fleet/plugin-data/big-boi/store.db`).
- **Public Realm (AWS CDK, zero-DB):** Incremental Go SSG (`templ` + `goldmark` + Chroma + Swup v4 + TypeScript islands) published via S3 diff sync + CloudFront + Route 53 + ACM + **AppSync Events** (`/public/events`, `/public/references`) + ARM64 Lambda Function URL (`/api/interest/*` token-gated private Interest RSS/JSON feeds and `/api/ingest/health`).

See [docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md) for architecture details and [docs/SELF_HOSTING.md](./docs/SELF_HOSTING.md) to install and self-host Big Boi on your own Fleet Lighthouse.

## Prerequisites

- Go `>= 1.27` (`go tool templ` is declared in `go.mod`)
- Typst (`typst >= 0.15`)
- `esbuild`, `golangci-lint`, `pnpm`, Node `>= 22`

Install Homebrew dependencies on macOS:

```bash
brew bundle
pnpm install
```

## Commands

```bash
make dev         # Run standalone local server (Studio at :7810, public site at :4321, zero Fleet/OIDC required)
make generate    # Build Studio SPA, esbuild islands, Tailwind site CSS, and templ Go files
make test        # Run Go (-race) and TypeScript tests
make check       # Run full verification (Go tests, golangci-lint, pnpm check/build, CDK synth)
make package     # Build darwin/arm64 release tarball in dist-release/
```
