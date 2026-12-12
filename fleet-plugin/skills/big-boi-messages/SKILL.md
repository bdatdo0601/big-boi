---
name: big-boi-messages
description: Read, search, send, and react to personal messages across macOS iMessage (darwin only), Signal, and Android Google Messages (RCS/SMS/MMS) via `mcp__big-boi-messages__*`.
mcp_servers: [big-boi-messages]
exposure: personal_devices
---

# Big Boi Unified Messaging Integration

Use `mcp__big-boi-messages__*` tools to inspect accounts, list or search conversations, read message history, send messages, and add reactions across personal messaging providers managed in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).

## Unified Tools

- `messages_health` (read-only): Check host OS capabilities, `chat.db` / Messages.app status (macOS), `signal-cli` daemon health, and paired Google Messages sessions.
- `messages_list_accounts` (read-only): List configured accounts across `imessage`, `signal`, and `gmessages` (or filter by `provider`).
- `messages_list_chats` (read-only): List recent chats for one `provider`, or omit `provider` to fan out across all supported providers merged by recency.
- `messages_read_messages` (read-only): Read recent messages in a chat (used by Fleet conversation reconciliation even when `provider` is omitted). Pass `refresh: true` on `gmessages` to backfill from the phone.
- `messages_search_messages` (read-only): Search message history by keyword in one `provider` or across all enabled providers.
- `messages_send_message` (approval required): Send a message via `imessage`, `signal`, or `gmessages`. Always specify `provider` explicitly when multiple providers are configured.
- `messages_send_reaction` (approval required): Add or remove an emoji reaction on `signal` (`target_timestamp`) or `gmessages` (`message_id`). iMessage does not support programmatic Tapback reactions.

## Provider Setup & Host Rules

- **iMessage (`imessage`, macOS `darwin` only):** Requires Full Disk Access for `~/Library/Messages/chat.db` and Automation permission for `Messages.app`. Disabled automatically on Linux hosts. Real-time events stream via `/internal/stream/imessage`.
- **Signal (`signal`):** Backed by `signal-cli` JSON-RPC daemon and SQLite history. Link a device via QR code or configure `rpc_url` in Studio. Real-time events stream via `/internal/stream/signal`.
- **Google Messages (`gmessages`):** Backed by pure-Go `libgm` and SQLite history for Android RCS/SMS/MMS. Pair an Android phone via Google Account + emoji confirmation in Studio. Real-time events stream via `/internal/stream/gmessages`.

## Safety

- All read/search tools are read-only and auto-allowed under `writes_only`.
- Outbound writes (`messages_send_message`, `messages_send_reaction`) require approval under `writes_only`. Confirm `provider`, `account`, and recipient/chat ID before sending.
