<h1 align="center">agentsync</h1>

<p align="center">
  Daily-driver CLI for AI agent harness, skill, memory, repository, and thread hygiene.
</p>

<p align="center">
  <a href="https://github.com/Dvorinka/agentsync/actions/workflows/ci.yml"><img src="https://github.com/Dvorinka/agentsync/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Dvorinka/agentsync" alt="License"></a>
</p>

## Why `agentsync`?

Multi-agent setups accumulate silent drift across harnesses (`Claude`, `Codex`, `Gemini`, `OpenCode`, `T3 Code`), shared skill directories, Markdown memory indexes, local `$HOME/.local/bin` installs, and per-repo automation files. `agentsync` inspects all of them locally in one fast stdlib-only Go binary with deterministic exit codes and `--json` output.

## Install

```bash
go install github.com/Dvorinka/agentsync/cmd/agentsync@latest
```

Or build from source:

```bash
go build -o ~/.local/bin/agentsync ./cmd/agentsync
```

## Commands

### `agentsync doctor [--json] [--strict]`

Audits:
- **Harnesses**: JSON/TOML validity, instruction files (`CLAUDE.md`, `AGENTS.md`, `GEMINI.md`), inline secret patterns, and MCP server binary resolution on `$PATH`.
- **Skills**: broken symlinks in `~/.agents/skills` and harness skill dirs, missing `SKILL.md`, frontmatter (`name` + `description`), duplicate names, and >32 KiB bloat.
- **Agent memory**: `MEMORY.md` size against the 4 KiB budget, dangling `[[wiki-links]]`, and optional `gitleaks --no-git` scan when `gitleaks` is on `$PATH`.
- **Local binaries**: broken symlinks, missing executable permissions, and duplicate or shadowed binaries earlier in `$PATH`.

### `agentsync repo [--root DIR] [--fix] [--json]`

Checks:
- `AGENTS.md` portability (warns on workstation-local paths or raw secret patterns).
- `CLAUDE.md` `@AGENTS.md` shim (`--fix` creates `CLAUDE.md` pointing to `@AGENTS.md` when missing).
- `.gitignore` coverage for `.env`.
- `renovate.json` / `.github/renovate.json` JSON validity vs stale `.github/dependabot.yml` (`--fix` writes a minimal `renovate.json` with 7-day `minimumReleaseAge` if no dependency updater is configured).
- `.github/workflows/*.yml` presence.

### `agentsync threads [--db PATH] [--days N] [--json]`

Inspects T3 Code's SQLite projection store (`~/.t3/userdata/statev2.sqlite` or `state.sqlite`, read-only via `sqlite3`) and reports active, archived, and stale threads (>N days, default `14`), plus database size and per-provider active counts. Gracefully skips when the database or `sqlite3` is absent.

### `agentsync completion <bash|zsh|fish>` & `agentsync version`

Generates shell completions or prints the build version (`--json` supported on `version`).

## Exit codes

| Code | Meaning |
|---|---|
| `0` | Clean (or warnings only without `--strict`) |
| `1` | Warnings present with `--strict` |
| `2` | Failures detected |
| `5` | CLI usage or operational error |

## Development

```bash
gofmt -l .
go vet ./...
go test -race ./...
go build ./...
```

Stdlib only — zero external Go dependencies.

## License

[Apache-2.0](LICENSE)
