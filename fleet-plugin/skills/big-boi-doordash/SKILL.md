---
name: big-boi-doordash
description: >-
  Search DoorDash restaurants, grocery, and retail stores, manage carts and
  promotions, preview pricing, and safely place or reorder DoorDash orders via
  `mcp__big-boi-doordash__*` (backed by `dd-cli` and `doordash-mcp`).
mcp_servers: [big-boi-doordash]
exposure: personal_devices
---

# Big Boi DoorDash Integration

Use `mcp__big-boi-doordash__*` tools (fronted by `doordash-mcp` + `dd-cli` when installed on the lighthouse) and manage accounts or sign in via Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).

## Multi-Account Usage

1. Call `mcp__big-boi-doordash__doordash_list_accounts` to inspect connected accounts and `dd-cli` / Keychain bridge status.
2. When using REST fallback endpoints, pass optional `account: "<id>"` or omit to use the default account.

## Core Safety Workflow (with `doordash-mcp`)

1. **Inspect open carts first:** Call `doordash_list_carts` before adding items so you do not duplicate items in an existing cart.
2. **Use live location / saved address checks:** Confirm delivery address via `doordash_list_addresses` before checkout.
3. **Mandatory two-step checkout (NEVER skip or combine turns):**
   - Call `doordash_preview_order` with `cart_uuid` and `tip_cents`, present the full summary (store, delivery address, items, fees, tip, total, payment method summary, preview expiration), and ask for explicit confirmation.
   - Only after explicit confirmation in a subsequent turn, call `doordash_submit_order(preview_id, confirm: true)`.
   - If `status: "handoff_required"` is returned, share `checkout_url` immediately without retrying.
4. **Verify placement:** Call `doordash_order_status` after `doordash_submit_order` succeeds.

## Auth Recovery (`AUTH_REQUIRED` / `AUTH_EXPIRED`)

1. Call `doordash_health(refresh_auth: true)` to check Keychain bridge and `dd-cli` session status.
2. Re-authenticate via **Sign in to DoorDash** in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`) or run `dd-cli login` on the lighthouse.
