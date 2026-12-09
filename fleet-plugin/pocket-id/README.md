# Pocket ID Setup on Fleet Lighthouse

Big Boi Private Studio (`https://bigboi.fleet.datbdo.com`) uses **Pocket ID** (Passkey-only OIDC) behind `fleet edge` — no Cognito User Pool or Identity Pool required.

## 1. Run Pocket ID on Lighthouse (Mesh-Only)

Bind Pocket ID locally on `127.0.0.1:1411` and expose it over Nebula via `fleet edge` at `https://auth.fleet.datbdo.com`.

## 2. Create OIDC Client

- **Client Name:** `Big Boi Studio`
- **Client ID:** `big-boi-studio`
- **Public Client / PKCE:** Enabled (`S256`)
- **Callback URLs:**
  - `https://bigboi.fleet.datbdo.com/auth/callback`
  - `http://127.0.0.1:7810/auth/callback` (local dev)

## 3. Fleet Iframe / Private Network Access Notes

- For embedding `https://fleet.datbdo.com` inside Big Boi Studio (`https://bigboi.fleet.datbdo.com`), configure `fleet edge` to allow `Content-Security-Policy: frame-ancestors 'self' https://bigboi.fleet.datbdo.com`.
- `big-boi-daemon` already responds to `/api/ping` with `Access-Control-Allow-Private-Network: true` and `Access-Control-Allow-Origin` for `datbdo.com` so the public website can detect Nebula VPN quietly.
