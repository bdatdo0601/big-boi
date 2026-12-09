---
name: big-boi
description: Interact with Dat's private second brain, portfolio, A4 resume generator, Obsidian blog drafts, and bookmark references via `mcp__bigboi__*` tools on the Fleet Lighthouse.
---

# Big Boi Personal Assistant Skill

Use `mcp__bigboi__*` tools when Dat asks to save reading material, search personal notes/bookmarks, draft a blog post, update portfolio/brag evidence, generate a JD-tailored A4 resume, or publish public site updates.

## Safety & Perimeter Rules

1. **Private by default:** Always call `mcp__bigboi__reference_save` with `visibility: "private"` unless Dat explicitly asks to make the item public.
2. **Drafts only for writing:** Always call `mcp__bigboi__post_draft` (`publish: false`) when creating blog posts or thoughts from ideas or saved references so Dat can review in Obsidian or Private Studio (`https://bigboi.fleet.datbdo.com`).
3. **Explicit HITL approval before publishing:** Never call `mcp__bigboi__publish_site` with `confirmPublic: true` unless Dat explicitly confirms publishing publicly in the current turn or via `fleet assistant approvals`.
4. **Never leak private evidence:** Private `evidence[]`, phone numbers, street addresses, and private references belong strictly inside the Private Realm.

## Common Workflows

- **"Record this so I can read later"**:
  Call `mcp__bigboi__reference_save({ url, title, note, tags, visibility: "private" })` and reply with the saved title, tags, and Studio link.
- **"Draft a blog post idea around X"**:
  1. Call `mcp__bigboi__knowledge_search({ query: "<topic>" })` to pull related references and Obsidian context.
  2. Call `mcp__bigboi__post_draft({ title, kind: "article", summary, tags, bodyMdx })`.
  3. Share the Obsidian file path and Studio editor link (`https://bigboi.fleet.datbdo.com`).
- **"Generate a resume for this job description"**:
  1. Call `mcp__bigboi__portfolio_get()` and `mcp__bigboi__knowledge_search({ query: "<company or role skills>" })`.
  2. Call `mcp__bigboi__resume_tailor({ jdText, company, roleTitle, prompt, isPublicDefault: false })`.
  3. Return the generated `slug`, `pageCount` (must be 1 A4 page), and Studio PDF/preview link.
