# Fleet Plugin Onboarding RFC (`fleet plugin`)

This RFC specifies first-class plugin onboarding in the `fleet` CLI repository so personal plugins like `@big-boi/daemon` can be installed, routed by `fleet edge`, and wired into `fleet assistant` in a single command instead of manual launchd + caddy/edge configuration.

## 1. Plugin Manifest Contract (`manifest.json`)

Already shipped at `./manifest.json`:

```json
{
  "name": "big-boi",
  "version": "2.0.0",
  "description": "Private second-brain studio, portfolio & A4 resume engine, and public publisher plugin",
  "service": {
    "upstream": "http://127.0.0.1:7810",
    "health": "/healthz"
  },
  "edge": {
    "subdomain": "bigboi",
    "exposure": "mesh_only"
  },
  "mcp": {
    "url": "http://127.0.0.1:7810/mcp",
    "transport": "streamable-http",
    "tags": ["personal"]
  },
  "events": {
    "emits_prefix": "bigboi.",
    "subscribes": ["bigboi.*", "github.*"],
    "webhook": "http://127.0.0.1:7810/internal/fleet-events"
  },
  "skills": ["./skills/big-boi"]
}
```

## 2. Proposed `fleet plugin` CLI Commands (in `fleet` repo)

- `fleet plugin install <path-or-git-url> [--bootstrap]`
  1. Validates `manifest.json` against the plugin schema (enforcing `edge.exposure = "mesh_only"` unless explicitly confirmed).
  2. Copies/symlinks `manifest.json` to `~/.fleet/plugins/<name>/manifest.json` and installs declared `skills` to `~/.local/share/fleet/skills/<name>/`.
  3. Registers `mcp` (`url`, `transport`, `tags`) into `fleet assistant` MCP registry and calls `fleet assistant mcp-restart <name>`.
  4. Registers `events.webhook` + `events.subscribes` into the Lighthouse Event Dispatcher (`fleet events`) and enforces `emits_prefix` namespace ownership.
  5. Reloads `fleet edge` route table so `https://<edge.subdomain>.fleet.datbdo.com` proxies strictly on the Nebula mesh interface to `service.upstream` (never exposed publicly), injects Pocket ID headers if configured, and preserves CORS + Private Network Access (`Access-Control-Allow-Private-Network: true`) headers on `/api/ping`.
- `fleet plugin list` — show installed plugins, edge URLs, health (`/healthz`), MCP tool counts, and subscription status.
- `fleet plugin doctor <name>` — probe `service.upstream + service.health`, check `mcp` handshake, verify TLS/DNS on `<subdomain>.fleet.datbdo.com`, and verify event webhook delivery.
- `fleet plugin remove <name>` — stop service, remove edge route + MCP + webhook registrations, and uninstall skills cleanly.

## 3. Target UX Once Implemented in `fleet`

Onboarding a new Lighthouse plugin becomes:

```bash
fleet plugin install ~/workspace/big-boi/fleet-plugin --bootstrap
fleet plugin doctor big-boi
```
