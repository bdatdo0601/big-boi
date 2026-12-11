---
name: big-boi-doordash
description: Inspect DoorDash orders, delivery status, and stores across connected accounts via `mcp__big-boi-doordash__*`.
mcp_servers: [big-boi-doordash]
exposure: personal_devices
---

# Big Boi DoorDash Integration

Use `mcp__big-boi-doordash__*` tools to inspect DoorDash delivery orders and stores across connected accounts managed in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).

## Multi-Account Usage

1. Call `mcp__big-boi-doordash__doordash_list_accounts` to inspect available accounts.
2. Call `mcp__big-boi-doordash__doordash_list_orders`, `doordash_order_status`, or `doordash_search_stores` with optional `account: "<id>"`.
3. Add or rotate tokens in Big Boi Studio -> Integrations.
