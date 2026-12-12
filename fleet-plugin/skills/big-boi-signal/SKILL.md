---
name: big-boi-signal
description: Read, search, send, and react to personal Signal messages via `mcp__big-boi-signal__*` backed by `signal-cli` JSON-RPC and SQLite history.
mcp_servers: [big-boi-signal]
exposure: personal_devices
---

# Big Boi Signal Integration

Use `mcp__big-boi-signal__*` tools to inspect linked Signal accounts, list chats, read and search local Signal history, send messages, and add reactions. Real-time incoming, sync/self, reaction, and delete events stream to Fleet via `/internal/stream/signal`.

## Setup & Health

1. Call `mcp__big-boi-signal__signal_health` or `mcp__big-boi-signal__signal_list_accounts` to verify `signal-cli` and the JSON-RPC daemon.
2. Link a Signal device via QR code or manage `rpc_url` accounts in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).

## Safety

- Read/search tools (`signal_health`, `signal_list_accounts`, `signal_list_chats`, `signal_read_messages`, `signal_search_messages`) are read-only.
- Write tools (`signal_send_message`, `signal_send_reaction`) require approval under `writes_only`.
