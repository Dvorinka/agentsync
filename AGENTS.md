# AGENTS.md

`agentsync` is a single-binary Go CLI for auditing AI harness configurations, skill directories, markdown memory indexes, local binary shadowing, repository hygiene, and T3 Code thread state.

## Architecture

- `cmd/agentsync/main.go` — subcommand routing (`doctor`, `check`, `apply`, `repo`, `threads`, `mcp-proxy`, `completion`, `version`) and exit code handling.
- `internal/types.go` — shared severity, check result, and report structs.
- `internal/doctor.go` — checks for harness configs/hooks/MCPs, skill frontmatter/symlinks/size budgets, markdown memory indexes/links, and local bin shadowing.
- `internal/repo.go` — repository hygiene checks (`AGENTS.md`, `CLAUDE.md` shim, Renovate/Dependabot, `.gitignore`, CI workflows) and `--fix`.
- `internal/threads.go` — read-only T3 Code state SQLite summary and watchdog classifications (`statev2.sqlite` / `state.sqlite`).
- `internal/mcpproxy.go` — stdio-to-Streamable-HTTP MCP allowlist proxy.
- `internal/manifest.go` — declarative harness manifest checker and safe canonical-skill linker.
- `internal/output.go` — human and `--json` output renderers.
- `internal/completion.go` — bash/zsh/fish completion scripts.

## Commands

```bash
go vet ./...
go test -race ./...
go build ./cmd/agentsync
gofmt -l .
```

## Rules

- Stdlib first; zero external Go dependencies unless clearly justified.
- Never hardcode user-specific home paths, usernames, private domains, IPs, or tokens.
- Graceful skip (`status: skipped`) when an optional local tool (such as `sqlite3` or `gitleaks`) or harness directory is absent.
