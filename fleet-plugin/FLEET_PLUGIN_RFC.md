# Fleet Plugin Onboarding RFC (`fleet plugin`)

This RFC specifies first-class plugin onboarding in the `fleet` CLI repository so personal plugins like `big-boi` (`cmd/big-boi`) can be installed, stored in Fleet Plugin Store v2 (`~/.fleet/plugin-data/big-boi/store.db`), routed by `fleet edge`, and wired into `fleet assistant` in a single command instead of manual launchd + caddy/edge configuration.

## 1. Plugin Manifest Contract (`manifest.json`)

Shipped at `./fleet-plugin/manifest.json` (and bundled into release tarballs by `scripts/package-plugin-release.mjs`):

```json
{
  "name": "big-boi",
  "version": "2.0.0",
  "description": "Private second-brain studio, US Letter Typst resume engine, and incremental Go public publisher plugin",
  "source": "github:bdatdo0601/big-boi",
  "auto_update": true,
  "service": {
    "upstream": "http://127.0.0.1:7810",
    "health": "/healthz",
    "command": ["./runtime/big-boi", "serve"]
  },
  "storage": {
    "collections": { "...": "JSON Schema Draft 2020-12 collections in schemas/*.schema.json" }
  },
  "secrets": {
    "vault": "FleetAgent",
    "item": "plugin-big-boi"
  },
  "edge": {
    "subdomain": "bigboi",
    "exposure": "mesh_only",
    "frame_ancestors": ["https://datbdo.com", "https://*.datbdo.com"]
  },
  "mcp": {
    "url": "http://127.0.0.1:7810/mcp",
    "transport": "streamable-http",
    "tags": ["personal"]
  },
  "events": {
    "emits_prefix": "bigboi.",
    "subscribes": ["*"],
    "webhook": "http://127.0.0.1:7810/internal/fleet-events"
  },
  "skills": ["./skills/big-boi"]
}
```

## 2. `fleet plugin` CLI Commands

- `fleet plugin install [--setup] <path-or-github-ref>`
  1. Validates `manifest.json` against the plugin schema (enforcing `edge.exposure = "mesh_only"` unless explicitly confirmed).
  2. Downloads the release tarball (`./runtime/big-boi`, `./runtime/typst`, `schemas/`, `skills/`), registers `storage.collections` in Fleet Plugin Store v2 (`store.db`), and resolves `secrets` from `FleetAgent/plugin-big-boi`.
  3. Registers `mcp` (`url`, `transport`, `tags`) into `fleet assistant` MCP registry and installs declared `skills` to `~/.local/share/fleet/skills/<name>/`.
  4. Registers `events.webhook`, `events.subscribes`, `events.stream`, and `events.pull_sources` into the Lighthouse Event Dispatcher (`fleet events`) and enforces `emits_prefix` ownership.
  5. Reloads `fleet edge` route table so `https://<edge.subdomain>.fleet.datbdo.com` proxies strictly on the Nebula mesh interface to `service.upstream` (never exposed publicly), preserving CORS + Private Network Access (`Access-Control-Allow-Private-Network: true`) headers on `/api/ping`.
- `fleet plugin list` — show installed plugins, edge URLs, health (`/healthz`), MCP tool counts, and subscription status.
- `fleet plugin doctor <name>` — probe `service.upstream + service.health`, check `mcp` handshake, verify TLS/DNS on `<subdomain>.fleet.datbdo.com`, and verify event webhook delivery.
- `fleet plugin remove <name>` — stop service, remove edge route + MCP + webhook registrations, and uninstall skills cleanly.

## 3. Target UX

Onboarding the Big Boi plugin on Lighthouse:

```bash
fleet plugin install --setup github:bdatdo0601/big-boi
./bin/big-boi doctor
```
