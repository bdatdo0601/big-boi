---
name: big-boi-gmessages
description: Read, search, send, and react to personal Android RCS/SMS/MMS messages via `mcp__big-boi-gmessages__*` backed by pure-Go `libgm` and SQLite history.
mcp_servers: [big-boi-gmessages]
exposure: personal_devices
---

# Big Boi Google Messages Integration

Use `mcp__big-boi-gmessages__*` tools to inspect paired Android Google Messages phones, list RCS/SMS/MMS conversations, read and search message history, send messages, and add reactions. Real-time incoming, outgoing, reaction, and deletion events stream to Fleet via `/internal/stream/gmessages`.

## Setup & Health

1. Call `mcp__big-boi-gmessages__gmessages_health` or `mcp__big-boi-gmessages__gmessages_list_accounts` to verify paired phones and active connections.
2. Pair an Android phone via Google Account + emoji confirmation in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`) under **Google Messages → Pair Google Messages**.

## Safety

- Read/search tools (`gmessages_health`, `gmessages_list_accounts`, `gmessages_list_chats`, `gmessages_read_messages`, `gmessages_search_messages`) are read-only.
- Write tools (`gmessages_send_message`, `gmessages_send_reaction`) require approval under `writes_only`.
