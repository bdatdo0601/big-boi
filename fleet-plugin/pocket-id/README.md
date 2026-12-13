# Pocket ID Setup on Fleet Lighthouse

Big Boi Private Studio (`https://bigboi.<your-fleet-domain>`) uses **Pocket ID** (Passkey-only OIDC) behind `fleet edge` — no Cognito User Pool or Identity Pool required.

## 1. Run Pocket ID on Lighthouse (Mesh-Only)

Bind Pocket ID locally on `127.0.0.1:1411` and expose it over Nebula via `fleet edge` at `https://auth.<your-fleet-domain>`.

## 2. Create OIDC Client

- **Client Name:** `Big Boi Studio`
- **Client ID:** Auto-generated UUID assigned by Pocket ID when you save the client
- **Public Client / PKCE:** Enabled (`S256`) — or leave disabled and pass `--set pocket_id_client_secret=<SECRET>` below
- **Callback URLs:**
  - `https://bigboi.<your-fleet-domain>/auth/callback` (exact URL is shown in Studio → **Site & Domain**)
  - `http://127.0.0.1:7810/auth/callback` (local dev)

Save the generated **Client ID** into 1Password and restart the plugin on your lighthouse:

```bash
fleet plugin install --setup --set pocket_id_client_id=<CLIENT_ID> github:bdatdo0601/big-boi
```

(If **Public Client** is disabled on the client, also pass `--set pocket_id_client_secret=<CLIENT_SECRET>`.)

## 3. Fleet Iframe / Private Network Access Notes

- For embedding `https://<your-fleet-domain>` inside Big Boi Studio, `manifest.json` declares `edge.allow_parent_domain_framing: true`, allowing framing from the parent domain and its subdomains (`https://<parent>` and `https://*.<parent>`). `fleet edge` configures `Content-Security-Policy: frame-ancestors 'self' https://bigboi.<your-fleet-domain>` for the Fleet UI.
- The `big-boi serve` HTTP server (`internal/server`) responds to `/api/ping` with `Access-Control-Allow-Private-Network: true` and `Access-Control-Allow-Origin` for origins configured in Studio → **Site & Domain** so the public site can detect Nebula VPN quietly.
