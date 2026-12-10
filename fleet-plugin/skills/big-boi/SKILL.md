---
name: big-boi
description: Interact with Dat's private second brain, portfolio, single-page US Letter Typst resume generator, Obsidian blog drafts, and bookmark references via `mcp__big-boi__*` tools on the Fleet Lighthouse.
mcp_servers: [big-boi]
fleet_tags: [personal]
---

# Big Boi Personal Assistant Skill

Use `mcp__big-boi__bigboi_*` tools when Dat asks to save reading material, search personal notes/bookmarks, draft or proofread a blog post from `EmbedContext`, update portfolio/brag evidence, tailor a 1-page US Letter resume, or publish public site updates.

## Safety & Perimeter Rules

1. **Private by default:** Always call `mcp__big-boi__bigboi_save_reference` with `visibility: "private"` unless Dat explicitly asks to make the item public.
2. **Drafts only for writing:** Always call `mcp__big-boi__bigboi_upsert_post` (`published: false`) when creating blog posts or thoughts from ideas or saved references so Dat can review in Private Studio (`https://bigboi.fleet.datbdo.com`).
3. **Explicit HITL approval before publishing:** Never call `mcp__big-boi__bigboi_publish_site` with `confirmPublic: true` unless Dat explicitly confirms publishing publicly in the current turn or via `fleet assistant approvals`.
4. **Never leak private evidence:** Private `evidence[]`, phone numbers, street addresses, and private references belong strictly inside the Private Realm.

## Common Workflows

- **Proofreading or editing the active view (`EmbedContext`)**:
  1. Read `plugin`, `view`, `entity_id`, and `title` from the active `EmbedContext` line.
  2. Fetch the full item via `mcp__big-boi__bigboi_get_post({ idOrSlug })` or `mcp__big-boi__bigboi_get_portfolio()` and return targeted edits or call `mcp__big-boi__bigboi_upsert_post` with `published: false`.
- **"Record this so I can read later"**:
  Call `mcp__big-boi__bigboi_save_reference({ url, title, notes, tags, visibility: "private" })` and reply with the saved title, tags, and Studio link.
- **"Draft a blog post idea around X"**:
  1. Call `mcp__big-boi__bigboi_search({ query: "<topic>" })` to pull related references and Obsidian context.
  2. Call `mcp__big-boi__bigboi_upsert_post({ title, kind: "article", summary, tags, body, published: false })`.
  3. Share the Studio editor link (`https://bigboi.fleet.datbdo.com`).
- **"Tailor a 1-page US Letter resume for this job description / recruiter email"**:
  1. Call `mcp__big-boi__bigboi_get_portfolio()` and `mcp__big-boi__bigboi_search({ query: "<company or role skills>" })`.
  2. Review the full portfolio, decide which details to emphasize, remove unnecessary or low-relevance entries via `hidden_ids`, and tighten bullet wording via `overrides` (`workHighlights`, `projectHighlights`, `workOrder`, `projectOrder`, `skillOrder`, `summary`, `label`).
  3. Save the tailored configuration via `mcp__big-boi__bigboi_upsert_resume_variant` (including concise `tailoringNotes` on what was kept and removed).
  4. Call `mcp__big-boi__bigboi_render_resume_pdf({ variantId, density_hint: "auto" })` to compile the guaranteed 1-page US Letter PDF (`8.5" × 11"`).
  5. Return the generated `slug`, `pageCount` (guaranteed 1 US Letter page), `pdfPath`, and Studio link.
- **"Publish the site"**:
  Verify Dat explicitly confirmed in this turn, then call `mcp__big-boi__bigboi_publish_site({ confirmPublic: true })`.
- **"Review or curate incoming events / configure event rules"**:
  1. Call `mcp__big-boi__bigboi_list_events({ publicOnly: false })` to inspect events waiting in `private_review` vs already public events.
  2. Call `mcp__big-boi__bigboi_curate_event({ id, action })` with `"promote"` (publishes live via AppSync), `"demote"`, or `"delete"`. Never promote events from private repositories without explicit confirmation.
  3. Inspect or manage deterministic rules (`auto_public`, `private_review`, `ignore`) using `mcp__big-boi__bigboi_list_event_rules`, `mcp__big-boi__bigboi_upsert_event_rule`, and `mcp__big-boi__bigboi_delete_event_rule`.
