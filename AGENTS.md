# Repository Agent Instructions

## Definition of Done

- **Always push to `develop`:** Every implementation task is not done until all required checks pass and the verified commit is pushed directly to `origin/develop` (`git fetch origin develop && git rebase origin/develop && git push origin HEAD:develop`).
- Never leave completed work uncommitted or only on a local/feature branch unless the user explicitly asks to hold pushing.

## Git Workflow

- Push verified changes directly to `develop` (`git fetch origin develop && git rebase origin/develop && git push origin HEAD:develop`).
- Do not open pull requests unless the user explicitly asks for a PR.
- Use a linked git worktree branched off `origin/develop` (`git worktree add ... origin/develop`) when editing so concurrent agents do not collide on the primary checkout.

## Privacy & PII

- Never commit personal names, phone numbers, street addresses, postal codes, personal emails, or real private data into code, tests, fixtures, or documentation.
- Use generic placeholders such as `Sample User`, `user@example.com`, and `90210`.

## Verification Before Pushing

Run all checks in your worktree before pushing to `develop`:

- `pnpm fmt`
- `make generate`
- `go test -race ./...`
- `golangci-lint run ./...`
- `pnpm check`
- `pnpm build`
