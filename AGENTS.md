# Repository Agent Instructions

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
