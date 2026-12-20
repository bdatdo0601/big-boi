# Big Boi v2 Architecture

## Overview

Big Boi v2 splits responsibilities strictly between a **Private Realm** (running on the Fleet Lighthouse as a self-contained Go plugin) and a **Public Realm** (a zero-database, zero-Lambda, scale-to-zero AWS CDK stack).

```
┌─────────────────────────────────────────────────────────────────────────┐
│                PRIVATE REALM (Fleet Lighthouse — Mesh Only)             │
│  Network: Nebula mesh + fleet edge TLS | Auth: Pocket ID (Passkeys)     │
│  Secrets: 1Password (op-setup / fleet plugin secrets)                   │
│                                                                         │
│  • Single Go Binary (cmd/big-boi + internal/*):                         │
│    - Fleet Plugin Store v2 (~/.fleet/plugin-data/big-boi/store.db,      │
│      Litestream -> S3 backup) + --local SQLite fallback                 │
│    - JSON Schema Draft 2020-12 contracts (fleet-plugin/schemas/)        │
│    - Portfolio & Artifact manager (WebP/HEIC optimization, private      │
│      evidence, S3 big-media-<stage> public/ vs private/ prefix split)   │
│    - Typst deterministic single-page US Letter Resume Generator         │
│    - Two-way Obsidian <-> Private Studio Blog/Docs/Media sync           │
│    - Bluesky & X OAuth 2.0 PKCE social pollers + Jev auto-tagging       │
│    - Fleet Event Bus bridge (CEL-style allowlist/mute stream rules)     │
│    - Streamable HTTP MCP server (/mcp) + SKILL.md                       │
│    - Incremental Go SSG (templ + goldmark + Chroma + Swup v4 +          │
│      TypeScript islands in web-islands/ -> S3 diff sync)                │
│  • Embedded React Studio SPA (packages/studio via //go:embed)           │
│    at https://bigboi.<your-fleet-domain>                                │
└───────────────────────────────▲───────────────────────────┬─────────────┘
                                │ One-way push              │ Pull-only
                                │ (S3 diff sync, CF inval,  │ social/feed
                                │ AppSync Events, backup)   │ pollers
┌───────────────────────────────┴───────────────────────────▼─────────────┐
│              PUBLIC REALM (AWS CDK — Zero-DB, Zero-Lambda Stack)        │
│                                                                         │
│  CloudFront (OAC + ACM TLS + JS 2.0 viewer-request router.js)           │
│   ├── /*, /assets/*, /images/*, /data/* -> S3: big-public-site-<stage>  │
│   │    (Landing, Resume + /resume.pdf, Blogs + Giscus + RSS/JSON feeds, │
│   │     Docs & Changelogs, Thoughts, Hall of Media, Public Interest     │
│   │     [/interest/, /interest/rss.xml, /interest/feed.json], /events)  │
│   └── /media/*          -> S3: big-media-<stage> (OAC restricted        │
│                            strictly to /public/* prefix)                │
│                                                                         │
│  S3 Private Backup (big-private-backup-<stage>):                        │
│   └── Litestream SQLite backups (BLOCK_ALL public access, IAM write)    │
│                                                                         │
│  AppSync Events (big-boi-events-<stage>):                               │
│   └── /public/events, /public/references & /public/interest             │
│                                                                         │
│  Route 53 (<HOSTED_ZONE_ID>):                                           │
│   └── <domain>, www, reference, docs, blogs (fleet.* untouched)         │
└─────────────────────────────────────────────────────────────────────────┘
```

## Core Subsystems

### 1. Portfolio Tracker & Deterministic US Letter Resume Generator

- **Master Portfolio (`fleet-plugin/schemas/portfolio.schema.json`)**: Extends JSON Resume (`basic`, `work`, `volunteer`, `education`, `awards`, `publications`, `skills`, `languages`, `projects`, `interests`, `endorsements`) with `custom` (`affiliations`, `bio`, `keywordTags`, `contacts`), `faq`, first-class `artifacts[]` (referenced via `asset://<id>`), and private `evidence[]` linked to Obsidian brag notes.
- **PII Redaction**: `internal/render` deterministically strips `phone`, `address`, `postalCode`, private entries/artifacts, and all `evidence[]` before publishing to the public site.
- **JD-Tailored Versioning (`internal/resume`)**: Renders structured `ResumeDocument` payloads via **Typst** (`internal/resume/templates/resume.typ`, `paper: "us-letter"`) into deterministic 1-page US Letter PDFs (`fitsOnePage`, `fillPercent`, `overflowPt`), while pinning one `isPublicDefault` version for `/resume` and `/resume.pdf`.

### 2. Two-Way Obsidian Sync, Blog Editor & Incremental Go SSG

- **Unified Posts & Docs (`internal/content`, `internal/vault`)**: Supports `article` and `thought` posts across Obsidian, Studio, Bluesky, X, and Instagram imports, plus docs and generated git changelogs (`cmd/gen-changelog`).
- **Incremental Go SSG (`internal/render`, `web-islands/`, `internal/publish`)**: Compiles `templ` templates, `goldmark` + Chroma markdown, Tailwind CSS (`site.css`), and `esbuild`-bundled TypeScript + **Swup v4** client navigation islands (`app.js`), then diffs MD5/ETags via `.bigboi-site-manifest.json` to upload only changed files to S3 while preserving legacy `images/*` and `assets/legacy/*`.
- **Giscus**: Public articles enable Giscus comments (`giscusEnabled: true`) backed by GitHub Discussions with zero backend compute.

### 3. Real-Time Public Event Stream, References & Interest Stream

- **AppSync Events**: Lighthouse pushes sanitized `PublicEvent` and `PublicReference` messages to the `/public` namespace (`IAM` SigV4 publish auth). Static clients load `/data/events/*.json` and `/data/references.json` from CloudFront and subscribe via AppSync Events WebSocket for live updates.
- **References & Interest Stream (`internal/ingest`, `internal/interest`)**: Public references render at `reference.<domain>` (and `/share-target` jumps into Studio when on Nebula). Interest RSS/Atom feeds (`internal/interest`) are polled by Lighthouse for Studio curation; when visibility is set to `public`, `internal/render` emits a static `/interest/` shell plus `/interest/rss.xml` and `/interest/feed.json`, and subsequent RSS updates sync only `interest/rss.xml` and `interest/feed.json` via `LiveObjectPutter` + `/public/interest` AppSync notifications without rerendering `interest/index.html`.

### 4. Fleet Plugin Perimeter, VPN Detection & Assistant Integration

- **Fleet Kernel Boundary**: `big-boi` registers a standard Fleet plugin manifest (`fleet-plugin/manifest.json`) declaring its Go service command (`./runtime/big-boi serve`), collection schemas, 1Password secrets (`FleetAgent/plugin-big-boi`), edge subdomain (`bigboi`, `exposure: "mesh_only"`), Streamable HTTP `/mcp` endpoint (`personal` tag), `bigboi.*` Event Bus rules, and `fleet-plugin/skills/big-boi/SKILL.md`.
- **Nebula VPN Detection & Assistant Iframe**:
  - The public site performs a non-blocking mesh probe toward `https://bigboi.<your-fleet-domain>/api/ping` (returning CORS + `Access-Control-Allow-Private-Network: true`). When on Nebula, the UI reveals direct Studio links.
  - Inside Private Studio (`https://bigboi.<your-fleet-domain>`), a collapsible panel embeds `https://<your-fleet-domain>` so the user can interact with the Fleet Assistant alongside portfolio, drafts, and references.
- **Resilience When Lighthouse Is Down**:
  - The public site stays 100% available on S3 + CloudFront + AppSync Events.
  - Emergency static rebuilds and S3 publishes can run via `.github/workflows/publish-escape-hatch.yml`.
