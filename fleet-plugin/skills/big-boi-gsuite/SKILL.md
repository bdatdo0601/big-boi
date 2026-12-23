---
name: big-boi-gsuite
description: Access personal Gmail messages, Google Calendar events, Google Maps (places, routes, weather, URLs), and Google Flights searches via `mcp__big-boi-gsuite__*`.
mcp_servers: [big-boi-gsuite]
exposure: personal_devices
---

# Big Boi GSuite Integration

Use `mcp__big-boi-gsuite__*` tools to search/read/send email, manage calendar events, query Google Maps, and search Google Flights across personal accounts managed in Big Boi Studio (`/integrations`).

## Multi-Account Usage

1. Call `mcp__big-boi-gsuite__gsuite_list_accounts` first whenever multiple Google accounts exist or when the target account is unclear. It also reports `extras` availability for Google Maps and Google Flights.
2. Pass `account: "<id>"` on subsequent Gmail/Calendar tool calls to target a specific account, or omit it to use the default enabled account.

## Email Attachments

- `gsuite_get_attachment` downloads and base64url-decodes Gmail attachments (`message_id`, `attachment_id`, optional `save_path`, optional `max_chars` default 100,000):
  - Text-like attachments (`text/plain`, `text/html`, `text/csv`, `application/json`, etc.) return decoded text inline.
  - `application/pdf` attachments save to `/work/in/<filename>` (fallback `gmail-attachment-<attachment_id>.pdf`), extract text via `pdftotext`/`pypdf`, and return both path and extracted text.
- `gsuite_send_email` accepts an optional `attachments` array (up to 20 MB total decoded size).
- Pass `{ "filename": "<name>", "content_base64": "<base64>" }` for inline bytes (recommended from isolated sandboxes), or `{ "path": "<absolute-host-path>" }` for files readable by `big-boi`.
- `mimeType` is optional and inferred from the filename extension (`pdf`, `png`, `jpg`, `jpeg`, `gif`, `csv`, `txt`, `md`, `zip`, `docx`, `xlsx`, `pptx`, `ics`, etc.) or file content when omitted.

## Calendar `fromGmail` Guard

- Auto-imported reservation events (`eventType: "fromGmail"`) reject adding external attendees via `gsuite_update_event`.
- Copy the event title, times, location, and details into `gsuite_create_event` with `attendees`, or share the itinerary with `gsuite_send_email`.

## Google Maps

- Read-only Maps tools (`search_places`, `lookup_weather`, `compute_routes`, `search_along_route`, `resolve_names`, `resolve_maps_urls`) are proxied from `https://mapstools.googleapis.com/mcp`.
- Authenticated via `BIGBOI_GOOGLE_MAPS_API_KEY` from `plugin-big-boi` or an encrypted Studio override in Big Boi Studio -> Integrations.

## Google Flights

- Read-only flight and date search tools are proxied from Big Boi's managed `fli-mcp` runtime (`${DATA_DIR}/runtimes/fli-mcp`, overridable via `BIGBOI_GOOGLE_FLIGHTS_MCP_BIN`).
- Pairs with Gmail booking confirmations, Calendar trip events, and Google Maps airport/hotel routing inside the same `big-boi-gsuite` server.

## Real-Time Gmail Push (Pub/Sub -> Fleet Inbox)

- `big-boi` supports real-time Gmail `users.watch` push notifications via Fleet's `gsuite` `push_source` (`/internal/webhooks/gsuite`), keeping `/internal/pull/gsuite` as a 5-minute Calendar + fallback reconciliation pass.
- Configure `google_pubsub_topic` (`BIGBOI_GOOGLE_PUBSUB_TOPIC`), plus OIDC verification (`BIGBOI_GOOGLE_PUBSUB_AUDIENCE` / `BIGBOI_GOOGLE_PUBSUB_SERVICE_ACCOUNT`) or a shared secret (`BIGBOI_GSUITE_WEBHOOK_SECRET`), and point the Google Cloud Pub/Sub Push subscription to `https://<inbox-domain>/in/<token>/gsuite`.
- Run `scripts/setup-gmail-push.sh` to automate the Fleet inbox redeploy, GCP Pub/Sub topic/subscription + OIDC setup, and `fleet plugin setup` configuration.

## Safety

- Google Maps and Google Flights tools are read-only and auto-allowed under `writes_only`.
- Gmail and Calendar writes (`gsuite_send_email`, `gsuite_create_event`, `gsuite_update_event`, `gsuite_delete_event`) require approval under the server's `writes_only` policy.
- Manage OAuth connections and account defaults in Big Boi Studio -> Integrations.
