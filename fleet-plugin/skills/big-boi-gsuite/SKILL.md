---
name: big-boi-gsuite
description: Access Dat's personal Gmail messages, Google Calendar events, Google Maps (places, routes, weather, URLs), and Google Flights searches via `mcp__big-boi-gsuite__*`.
mcp_servers: [big-boi-gsuite]
exposure: personal_devices
---

# Big Boi GSuite Integration

Use `mcp__big-boi-gsuite__*` tools to search/read/send email, manage calendar events, query Google Maps, and search Google Flights across personal accounts managed in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).

## Multi-Account Usage

1. Call `mcp__big-boi-gsuite__gsuite_list_accounts` first whenever multiple Google accounts exist or when the target account is unclear. It also reports `extras` availability for Google Maps and Google Flights.
2. Pass `account: "<id>"` on subsequent Gmail/Calendar tool calls to target a specific account, or omit it to use the default enabled account.

## Calendar `fromGmail` Guard

- Auto-imported reservation events (`eventType: "fromGmail"`) reject adding external attendees via `gsuite_update_event`.
- Copy the event title, times, location, and details into `gsuite_create_event` with `attendees`, or share the itinerary with `gsuite_send_email`.

## Google Maps

- Read-only Maps tools (`search_places`, `lookup_weather`, `compute_routes`, `search_along_route`, `resolve_names`, `resolve_maps_urls`) are proxied from `https://mapstools.googleapis.com/mcp`.
- Authenticated via `BIGBOI_GOOGLE_MAPS_API_KEY` from `plugin-big-boi` or an encrypted Studio override in Big Boi Studio -> Integrations.

## Google Flights

- Read-only flight and date search tools are proxied from Big Boi's managed `fli-mcp` runtime (`${DATA_DIR}/runtimes/fli-mcp`, overridable via `BIGBOI_GOOGLE_FLIGHTS_MCP_BIN`).
- Pairs with Gmail booking confirmations, Calendar trip events, and Google Maps airport/hotel routing inside the same `big-boi-gsuite` server.

## Safety

- Google Maps and Google Flights tools are read-only and auto-allowed under `writes_only`.
- Gmail and Calendar writes (`gsuite_send_email`, `gsuite_create_event`, `gsuite_update_event`, `gsuite_delete_event`) require approval under the server's `writes_only` policy.
- Manage OAuth connections and account defaults in Big Boi Studio -> Integrations.
