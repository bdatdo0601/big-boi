---
name: big-boi-imessage
description: Read, search, and send personal macOS iMessages via `mcp__big-boi-imessage__*` (macOS hosts only; gated by `os: ["darwin"]`).
mcp_servers: [big-boi-imessage]
exposure: personal_devices
---

# Big Boi iMessage Integration

Use `mcp__big-boi-imessage__*` tools to read recent macOS Messages chats, search message history, and send messages. Real-time incoming and self messages stream to Fleet via `/internal/stream/imessage`.

## Host Requirements (macOS Only)

1. Call `mcp__big-boi-imessage__imessage_health` if reading or sending fails.
2. iMessage requires a macOS (`darwin`) lighthouse with **Full Disk Access** (for `~/Library/Messages/chat.db`) and **Automation → Messages** permission. On Linux hosts, iMessage MCP and SSE streaming are disabled.

## Multi-Account & Safety

- Configure or test iMessage in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).
- All read/search tools are read-only (`imessage_health`, `imessage_list_accounts`, `imessage_list_chats`, `imessage_read_messages`, `imessage_search_messages`).
- Outbound sends (`imessage_send_message`) require approval under `writes_only`. Confirm recipient/chat GUID before sending.
