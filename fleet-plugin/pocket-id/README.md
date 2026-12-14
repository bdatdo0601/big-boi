# Fleet Core Edge SSO for Big Boi Studio

Big Boi Private Studio (`https://bigboi.<your-fleet-domain>`) delegates authentication to **Fleet Core Edge** (`fleet edge` + Pocket ID). You do **not** need a separate Pocket ID OIDC client, callback URL, client secret, or `BIGBOI_SESSION_SECRET` override for Studio auth.

## 1. Enable Fleet Core Edge Auth

Configure OIDC once on the Fleet lighthouse (`fleet auth setup`) with callback URL `https://<your-fleet-domain>/_fleet/auth/callback`.

## 2. Plugin Edge Policy (`fleet-plugin/manifest.json`)

Big Boi declares its edge policy in `manifest.json`:

- **`edge.auth.mode`:** `"sso"` (`parent` cookie scope `.your-fleet-domain` for single sign-on across Fleet and Studio)
- **`edge.auth.groups`:** `["big_boi_admin"]`
- **`edge.auth.machine_paths`:** `["/healthz", "/api/ping", "/mcp", "/internal/fleet-events"]`
- **Token verification:** `big-boi serve` verifies the `X-Fleet-Identity` Ed25519 JWT injected by `fleet edge` against `FLEET_IDENTITY_PUBKEY` / `FLEET_AUTH_JWKS_URL` (`http://127.0.0.1:7443/v1/auth/jwks`).

## 3. Fleet Iframe / Private Network Access Notes

- For embedding `https://<your-fleet-domain>` inside Big Boi Studio, `manifest.json` declares `edge.allow_parent_domain_framing: true`, allowing framing from `https://<parent>` and `https://*.<parent>`.
- `big-boi serve` responds to `/api/ping` with `Access-Control-Allow-Private-Network: true` and configured CORS origins so the public site can detect Nebula VPN cleanly.
