---
name: big-boi-github
description: Query repositories, pull requests, issues, and CI workflow runs or perform approved GitHub mutations across connected accounts via `mcp__big-boi-github__*`.
mcp_servers: [big-boi-github]
exposure: personal_devices
---

# Big Boi GitHub Integration

Use `mcp__big-boi-github__*` tools for GitHub repository, PR, issue, and GitHub Actions workflow inspection and approved actions across connected accounts managed in Big Boi Studio (`https://bigboi.fleet.datbdo.com/integrations`).

## Multi-Account Usage

1. Call `mcp__big-boi-github__github_list_accounts` to inspect connected GitHub handles (`personal`, `work`, etc.).
2. Pass `account: "<id>"` on read/write calls (`github_list_repos`, `github_list_prs`, `github_get_pr`, `github_list_issues`, `github_list_workflow_runs`) or omit to use the default enabled account.

## Events & Webhooks

- GitHub push webhooks received at Fleet edge forward directly to Big Boi (`/internal/webhooks/github`), verify `X-Hub-Signature-256`, and emit normalized `bigboi.github.*` events (`bigboi.github.pr.merged`, `bigboi.github.release`, `bigboi.github.workflow_run.*`).
- Never bypass `writes_only` approvals for `github_create_issue`, `github_comment_issue`, or `github_merge_pr`.
