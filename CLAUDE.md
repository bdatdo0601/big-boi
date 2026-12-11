# Claude Code Instructions

Follow [AGENTS.md](./AGENTS.md) for all work in this repository.

## Key Rules

- **Definition of Done — push directly to `develop`:** Every implementation task is not done until all required checks pass and the verified commit is rebased and pushed directly to `origin/develop` (`git fetch origin develop && git rebase origin/develop && git push origin HEAD:develop`). Never stop with changes only local unless the user explicitly asks to hold pushing. Do not open pull requests unless explicitly requested.
- **Worktrees:** Edit inside a linked git worktree off `origin/develop`, not in the shared primary checkout.
- **No PII:** Never commit personal names, phone numbers, addresses, postal codes, emails, or real private data in code, tests, fixtures, or docs.
- **Required checks:** Run `pnpm fmt`, `make generate`, `go test -race ./...`, `golangci-lint run ./...`, `pnpm check`, and `pnpm build` before pushing.
