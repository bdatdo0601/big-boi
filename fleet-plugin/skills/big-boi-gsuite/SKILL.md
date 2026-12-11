---
name: big-boi-gsuite
description: Access Dat's personal Gmail messages and Google Calendar events across connected GSuite accounts via `mcp__big-boi-gsuite__*`.
mcp_servers: [big-boi-gsuite]
exposure: personal_devices
---

# Big Boi GSuite Integration

Use `mcp__big-boi-gsuite__*` tools to search/read/send email and manage calendar events across connected Google Workspace accounts managed in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).

## Multi-Account Usage

1. Call `mcp__big-boi-gsuite__gsuite_list_accounts` first whenever multiple Google accounts exist or when the target account is unclear.
2. Pass `account: "<id>"` on subsequent tool calls to target a specific account, or omit it to use the default enabled account.

## Calendar `fromGmail` Guard

- Auto-imported reservation events (`eventType: "fromGmail"`) reject adding external attendees via `gsuite_update_event`.
- Copy the event title, times, location, and details into `gsuite_create_event` with `attendees`, or share the itinerary with `gsuite_send_email`.

## Safety

- Writes (`gsuite_send_email`, `gsuite_create_event`, `gsuite_update_event`, `gsuite_delete_event`) require approval under the server's `writes_only` policy.
- Manage OAuth connections and account defaults in Big Boi Studio -> Integrations.
