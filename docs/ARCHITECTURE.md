# Big Boi v2 Architecture

## Overview

Big Boi v2 splits responsibilities strictly between a **Private Realm** (running on the Fleet Lighthouse as a self-contained plugin) and a **Public Realm** (a zero-database, scale-to-zero AWS CDK stack).

```
┌─────────────────────────────────────────────────────────────────────────┐
│                PRIVATE REALM (Fleet Lighthouse — Mesh Only)             │
│  Network: Nebula mesh + fleet edge TLS | Auth: Pocket ID (Passkeys)     │
│  Secrets: 1Password (op-setup)                                          │
│                                                                         │
│  • TypeScript Daemon (packages/daemon):                                 │
│    - SQLite + Drizzle + FTS5 + sqlite-vec (Litestream -> S3 backup)     │
│    - Git content mirror (big-boi-content) for offline escape hatch      │
│    - Portfolio & Artifact manager (WebP optimization, private evidence) │
│    - Typst deterministic single-page A4 Resume Generator (JD-tailored)  │
│    - Two-way Obsidian <-> Private Studio Blog Editor sync               │
│    - Social & GitHub pollers + SQS outbound long-poll ingest worker     │
│    - Fleet Event Bus bridge (default-deny public allowlist projector)   │
│    - Streamable HTTP MCP server (mcp__bigboi__*) + SKILL.md             │
│    - Warm incremental Astro builder (3-10s rebuilds -> s3 sync)         │
│  • Private Studio UI (packages/studio) at bigboi.fleet.datbdo.com       │
│    - Embedded Fleet Assistant iframe/quick-nav -> fleet.datbdo.com      │
└───────────────────────────────▲───────────────────────────┬─────────────┘
                                │ One-way push              │ Outbound SQS
                                │ (S3 sync, CF inval,       │ long-poll
                                │ AppSync Events, backup)   │ (0 open ports)
┌───────────────────────────────┴───────────────────────────▼─────────────┐
│                   PUBLIC REALM (AWS CDK — Zero-DB Stack)                │
│                                                                         │
│  CloudFront (OAC + ACM TLS + viewer-request subdomain CF Function)      │
│   ├── /*              -> S3: big-public-site-<stage>                    │
│   │                      (Landing, Portfolio, Resume + /resume.pdf,     │
│   │                       Blogs + Giscus + Pagefind + RSS,              │
│   │                       Docs & Changelogs + Graph View,               │
│   │                       /data/events/*.json, /data/references.json)   │
│   └── /api/ingest/*   -> Lambda Function URL (ARM64)                    │
│                          ├── /share, /webhook -> SQS big-ingest-queue   │
│                          └── /presign -> S3 big-private-backup/ingest-tmp│
│                                                                         │
│  AppSync Events (big-boi-events-<stage>):                               │
│   └── /public/events & /public/references (IAM publish, API_KEY/IAM sub)│
│                                                                         │
│  Route 53 (Z0740047R4VY34Y3PM06):                                       │
│   └── datbdo.com, www, reference, docs, blogs (fleet.* untouched)       │
└─────────────────────────────────────────────────────────────────────────┘
```

## Core Subsystems

### 1. Portfolio Tracker & Deterministic A4 Resume Generator

- **Master Portfolio (`MasterPortfolioSchema`)**: Extends JSON Resume (`basic`, `work`, `volunteer`, `education`, `awards`, `publications`, `skills`, `languages`, `projects`, `interests`, `endorsements`) with `custom` (`affiliations`, `bio`, `keywordTags`, `contacts`), `faq`, first-class `artifacts[]` (referenced via `asset://<id>` instead of inline base64), and private `evidence[]` linked to Obsidian brag notes.
- **PII Redaction (`toPublicPortfolio`)**: Deterministically strips `phone`, `address`, `postalCode`, private entries/artifacts, and all `evidence[]` before publishing to the public site.
- **JD-Tailored Versioning (`ResumeVersionSchema`)**: Generates role-specific snapshots rendered via **Typst** to deterministic 1-page A4 PDFs (`pageCount === 1`), while pinning one `isPublicDefault` version for `/resume` and `/resume.pdf`.

### 2. Two-Way Obsidian & Private Studio Blog Editor

- **Unified `PostDocumentSchema`**: Supports `kind: "article" | "thought"` across Obsidian, Studio, Bluesky, GitHub, and manual imports (LinkedIn/Instagram).
- **Smooth Two-Way Sync**: Tracks `status` (`draft | published | archived`), `publish` boolean, `contentHash`, `hasUnpublishedChanges`, and `giscusEnabled`. Editing in Obsidian updates SQLite + Studio state; editing metadata/status in Studio updates the `.mdx` frontmatter in Obsidian cleanly.
- **Giscus**: Public articles enable Giscus comments (`giscusEnabled: true`) backed by GitHub Discussions with zero backend compute.

### 3. Separate Documentation, Changelogs & Graph View

- Docs and changelogs live in the unified Astro + React app (`/docs`, `/changelogs`, and fast-path `docs.datbdo.com`).
- Build-time parsing of `[[wikilinks]]` produces `graph.json`, rendered via a lazy-loaded React island.

### 4. Real-Time Public Event Stream & References

- **AppSync Events**: Lighthouse pushes sanitized `PublicEvent` and `PublicReference` messages to the `/public` namespace (`IAM` publish auth). Static clients load `data/events/latest.json` / `data/references.json` from CloudFront and subscribe to AppSync Events for instant live updates.
- **Off-VPN Mobile `/share-target`**: `reference.datbdo.com/share-target` authenticates via a revocable per-device Bearer token verified against **SSM Parameter Store** (`/big-boi/<stage>/ingest-device-tokens`) with constant-time SHA-256 comparison, staging media via pre-signed S3 URLs (`ingest-tmp/*`, 7-day auto-expiry) and queuing metadata on **SQS** (`big-ingest-queue`).

### 5. Fleet Plugin Perimeter, VPN Detection & Assistant Integration

- **Fleet Kernel Boundary**: Fleet remains agnostic to Big Boi; `big-boi` registers a generic plugin manifest (edge route `bigboi.fleet.datbdo.com`, Streamable HTTP `/mcp` gated by `personal` tag, `skills/big-boi/SKILL.md`, and `bigboi.*` Event Bus prefix).
- **Nebula VPN Detection & Assistant Iframe**:
  - Public `datbdo.com` performs a quiet, non-blocking mesh probe toward the Lighthouse/Studio health endpoint (requiring CORS + Chrome Private Network Access `Access-Control-Allow-Private-Network: true` headers on the mesh endpoint). When on Nebula, the UI surfaces a quick jump to Studio (`bigboi.fleet.datbdo.com`).
  - Inside Private Studio (`bigboi.fleet.datbdo.com`), a collapsible panel/iframe embeds `https://fleet.datbdo.com` (requiring same-origin/CSP `frame-ancestors` allowance on `fleet edge`) so you can chat with the always-on Fleet Assistant alongside your portfolio, drafts, and references.
- **Resilience When Lighthouse Is Down**:
  - Public site stays 100% up on S3 + CloudFront + AppSync Events.
  - Obsidian edits continue locally and sync when Lighthouse returns; urgent publishes use the `big-boi-content` Git repo + GitHub Actions escape hatch.
  - Mobile shares and webhooks buffer durably in SQS for up to 14 days.

## Phased Roadmap

1. **Phase 1 (Current):** Clean greenfield monorepo, strict TypeScript + Oxlint (`anti-slop` + `@interfere/landmines`) + `oxfmt`, `@big-boi/schema`, and zero-DB AWS CDK `@big-boi/infra`.
2. **Phase 2:** Private Realm TypeScript daemon (`packages/daemon`), SQLite + FTS5 + `sqlite-vec`, Litestream backup, Git mirror, Pocket ID OIDC, SQS worker, Fleet Event bridge, and `mcp__bigboi__*` + `SKILL.md`.
3. **Phase 3:** Typst A4 resume engine + Private Studio UI (`packages/studio`) with two-way blog editor, artifact manager, and Fleet Assistant panel.
4. **Phase 4:** Unified Public Astro + React site (`packages/web`) with Giscus, Pagefind, Graph View, AppSync Events live feeds, PWA `/share-target`, and Nebula VPN detection.
5. **Phase 5:** Data migration from legacy Amplify/S3, Route 53 cutover (`attachCustomDomains=true`), and retirement of legacy stacks.
