# Big Boi v2

Personal website, digital garden, portfolio & A4 resume engine, bookmark curator, and Fleet-integrated second brain.

## Architecture

- **Private Realm (Fleet Lighthouse plugin):** Self-contained TypeScript daemon + SQLite (FTS5 + `sqlite-vec`) + Litestream backups + Git content mirror (`big-boi-content`), secured by Nebula mesh + Pocket ID (Passkey OIDC), exposing `mcp__bigboi__*` tools and `bigboi.*` events on Fleet's Event Bus.
- **Public Realm (AWS CDK, zero-DB):** S3 + CloudFront (OAC + subdomain router) + Route 53 + ACM + **AppSync Events** (`/public/events`, `/public/references`) + SQS-backed Ingest Lambda (off-VPN mobile `/share-target` & webhooks) + private Backup S3 bucket.

See [docs/ARCHITECTURE.md](./docs/ARCHITECTURE.md) for the full design and phased roadmap.

## Workspace Packages

- `packages/schema` (`@big-boi/schema`) — Shared Zod v4 schemas, PII-redacted public projections, and Event contracts.
- `packages/infra` (`@big-boi/infra`) — AWS CDK stack, CloudFront viewer-request subdomain router, and SQS/S3/SSM Ingest Lambda.

## Commands

```bash
pnpm install
pnpm check       # fmt:check + lint (oxlint + anti-slop + landmines) + typecheck + test
pnpm build
```
