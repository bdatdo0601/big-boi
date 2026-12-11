# Pocket ID Setup on Fleet Lighthouse

Big Boi Private Studio (`https://bigboi.fleet.datbdo.com`) uses **Pocket ID** (Passkey-only OIDC) behind `fleet edge` — no Cognito User Pool or Identity Pool required.

## 1. Run Pocket ID on Lighthouse (Mesh-Only)

Bind Pocket ID locally on `127.0.0.1:1411` and expose it over Nebula via `fleet edge` at `https://auth.fleet.datbdo.com`.

## 2. Create OIDC Client

- **Client Name:** `Big Boi Studio`
- **Client ID:** Auto-generated UUID assigned by Pocket ID when you save the client
- **Public Client / PKCE:** Enabled (`S256`) — or leave disabled and pass `--set pocket_id_client_secret=<SECRET>` below
- **Callback URLs:**
  - `https://bigboi.fleet.datbdo.com/auth/callback`
  - `http://127.0.0.1:7810/auth/callback` (local dev)

Save the generated **Client ID** into 1Password and restart the plugin on your lighthouse:

```bash
fleet plugin install --setup --set pocket_id_client_id=<CLIENT_ID> github:bdatdo0601/big-boi
```

(If **Public Client** is disabled on the client, also pass `--set pocket_id_client_secret=<CLIENT_SECRET>`.)

## 3. Fleet Iframe / Private Network Access Notes

- For embedding `https://fleet.datbdo.com` inside Big Boi Studio (`https://bigboi.fleet.datbdo.com`), `manifest.json` declares `edge.frame_ancestors: ["https://datbdo.com", "https://*.datbdo.com"]` and `fleet edge` configures `Content-Security-Policy: frame-ancestors 'self' https://bigboi.fleet.datbdo.com` for the Fleet UI.
- The `big-boi serve` HTTP server (`internal/server`) responds to `/api/ping` with `Access-Control-Allow-Private-Network: true` and `Access-Control-Allow-Origin` for `https://datbdo.com` (and subdomains) so the public site can detect Nebula VPN quietly.
