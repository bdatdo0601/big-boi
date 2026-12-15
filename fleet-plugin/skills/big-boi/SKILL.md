---
name: big-boi
description: Interact with your private second brain, portfolio, single-page US Letter Typst resume generator, Obsidian blog drafts, and bookmark references via `mcp__big-boi__*` tools on the Fleet Lighthouse.
mcp_servers: [big-boi]
fleet_tags: [personal]
---

# Big Boi Personal Assistant Skill

Use `mcp__big-boi__bigboi_*` tools when the owner asks to save reading material, search personal notes/bookmarks, draft or proofread a blog post from `EmbedContext`, update portfolio/brag evidence, tailor a 1-page US Letter resume, or publish public site updates.

## Safety & Perimeter Rules

1. **Private by default:** Always call `mcp__big-boi__bigboi_save_reference` with `visibility: "private"` unless the owner explicitly asks to make the item public.
2. **Drafts only for writing:** Always call `mcp__big-boi__bigboi_upsert_post` (`published: false`) when creating blog posts or thoughts from ideas or saved references so the owner can review in Private Studio (`https://bigboi.<your-fleet-domain>`).
3. **Explicit HITL approval before publishing:** Never call `mcp__big-boi__bigboi_publish_site` with `confirmPublic: true` unless the owner explicitly confirms publishing publicly in the current turn or via `fleet assistant approvals`.
4. **Never leak private evidence:** Private `evidence[]`, phone numbers, street addresses, and private references belong strictly inside the Private Realm.

## Common Workflows

- **Proofreading or editing the active view (`EmbedContext`)**:
  1. Read `plugin`, `view`, `entity_id`, and `title` from the active `EmbedContext` line.
  2. Fetch the full item via `mcp__big-boi__bigboi_get_post({ idOrSlug })` or `mcp__big-boi__bigboi_get_portfolio()` and return targeted edits or call `mcp__big-boi__bigboi_upsert_post` with `published: false`.
- **"Record this so I can read later" / Discord `#references` capture**:
  Call `mcp__big-boi__bigboi_save_reference({ url, title, notes, tags, visibility, source })` (`visibility: "private"` by default unless `#public` or explicit public request is present; omit `tags` to let Big Boi scrape metadata and auto-tag via deterministic rules + Jev; pass `source: "discord"` when triggered from `#references`), then reply concisely with the saved title, assigned tags, and Studio link.
- **"Auto-tag or backfill untagged references"**:
  Call `mcp__big-boi__bigboi_enrich_references({ untaggedOnly: true })` (or `{ id }`) to re-scrape metadata and apply deterministic + Jev auto-tagging.
- **"Draft a blog post idea around X"**:
  1. Call `mcp__big-boi__bigboi_search({ query: "<topic>" })` to pull related references and Obsidian context.
  2. Call `mcp__big-boi__bigboi_upsert_post({ title, kind: "article", summary, tags, body, published: false })`.
  3. Share your Big Boi Studio editor link.
- **"Tailor a 1-page US Letter resume for this job description / recruiter email"**:
  1. Call `mcp__big-boi__bigboi_get_portfolio()` (and optionally `mcp__big-boi__bigboi_search({ query: "<company or role skills>" })` plus `mcp__big-boi__bigboi_seed_resume_document()` to get a baseline compact `ResumeDocument`).
  2. Author the tailored `ResumeDocument` (Layer 2): order `sections[]` for the target role, rewrite or tighten bullets using verified `evidence[]` metrics, and add or remove custom items (`sourceRef` omitted on assistant-authored entries). Keep the header compact (omit `header.label` and `summary` unless asked).
  3. Save the variant via `mcp__big-boi__bigboi_upsert_resume_variant({ name, targetCompany, roleTitle, job_description, tailoringNotes, visibility: "private", document })`.
  4. Compile deterministically via `mcp__big-boi__bigboi_compile_resume_pdf({ variantId })` (Layer 1) and inspect `{ fitsOnePage, pageCount, fillPercent, overflowPt, sectionHeights }`.
  5. If `fitsOnePage` is `false`, tighten verbose bullets or drop low-signal items using `overflowPt` and `sectionHeights`, update via `bigboi_upsert_resume_variant`, and recompile until `fitsOnePage: true`.
  6. Return `slug`, `pageCount`, `fillPercent`, `pdfPath`, and Studio link.
- **"Publish the site"**:
  Verify the owner explicitly confirmed in this turn, then call `mcp__big-boi__bigboi_publish_site({ confirmPublic: true })`.
- **"Review or curate incoming events / configure event rules"**:
  1. Call `mcp__big-boi__bigboi_list_events({ publicOnly: false })` to inspect events waiting in `private_review` vs already public events.
  2. Call `mcp__big-boi__bigboi_curate_event({ id, action })` with `"promote"` (publishes live via AppSync), `"demote"`, or `"delete"`. Never promote events from private repositories without explicit confirmation.
  3. Inspect or manage deterministic rules (`auto_public`, `private_review`, `ignore`) using `mcp__big-boi__bigboi_list_event_rules`, `mcp__big-boi__bigboi_upsert_event_rule`, and `mcp__big-boi__bigboi_delete_event_rule`.
- **"Search, read, list, or edit notes in your personal Obsidian vault"**:
  1. Use `mcp__big-boi__bigboi_vault_search({ query, limit })`, `mcp__big-boi__bigboi_vault_list({ prefix, limit })`, and `mcp__big-boi__bigboi_vault_read({ path })` for read-only exploration of the personal vault.
  2. Use `mcp__big-boi__bigboi_vault_write({ path, content })`, `mcp__big-boi__bigboi_vault_append({ path, content })`, `mcp__big-boi__bigboi_vault_move({ source_path, destination_path })`, and `mcp__big-boi__bigboi_vault_delete({ path })` for vault edits; writes inside configured `autoWriteDirs` (default `["Inbox"]`) run directly unless `readOnly` is enabled, while paths outside `autoWriteDirs` trigger interactive form elicitation before applying.
- **"Inspect or resolve Obsidian Inbox triage items"**:
  1. Inbox triage automatically routes confident notes into configured built-in or custom known directories and leaves uncertain notes untouched in `Inbox/`.
  2. When the owner explicitly asks to inspect or resolve inbox triage items, call `mcp__big-boi__bigboi_inbox_list_triage({ status })` (e.g. `"pending_review"`, `"left_in_inbox"`, or `"applied"`) and `bigboi_vault_read` as needed.
  3. Use `mcp__big-boi__bigboi_inbox_resolve({ id, action: "apply" | "undo" | "dismiss" })` to apply a pending proposal, revert an applied item, or dismiss an item.
- **"Look up people, daily logs, or flush/undo second-brain signals (`Auto/Daily/`, `Auto/People/`)"**:
  1. Call `mcp__big-boi__bigboi_vault_people_list({ query })` to find cross-channel contacts (`imessage`, `signal`, `gmessages`, `gmail`, `calendar`, `slack`, `github`) and their `notePath` under `Auto/People/`.
  2. Call `mcp__big-boi__bigboi_vault_search({ query, path_prefix: "Auto" })` and `bigboi_vault_read({ path })` to inspect recent conversations in `Auto/Daily/YYYY-MM-DD.md` or `Auto/People/<Name>.md`.
  3. Use `mcp__big-boi__bigboi_vault_signals_flush()` to process buffered events immediately or `bigboi_vault_signals_undo({ id })` to revert an automatic update cleanly.
