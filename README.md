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

### `agentsync check [--manifest PATH] [--json] [--strict]` / `agentsync apply [--dry-run]`

Validates the declarative harness manifest (default `~/.config/tdvorak/harness.yml`):

```yaml
version: 1
token_budgets:
  codex: 32768
forbidden_patterns: [superset, orca]
harnesses:
  codex:
    config: ~/.codex/config.toml
    skills_dir: ~/.codex/skills
    skill_source: ~/.agents/skills
    canonical_skills: [tdvorak-fullstack, jarvis]
    approved_mcp: [hyperresearch]
mcp_servers:
  neon:
    secret_refs:
      Authorization: ${file:~/.config/neon/token}
```

The checker enforces canonical skill presence, approved MCP server names in JSON/TOML harness configs, `${file:...}` secret bindings with private file permissions, forbidden retired-tool patterns, plaintext-secret hygiene, and a static token-budget proxy. It never prints secret values. `apply` only creates missing canonical-skill symlinks from `skill_source`; it never removes or overwrites existing paths. Use `--dry-run` first.

### `agentsync repo [--root DIR] [--fix] [--json]`

Checks:
- `AGENTS.md` portability (warns on workstation-local paths or raw secret patterns).
- `CLAUDE.md` `@AGENTS.md` shim (`--fix` creates `CLAUDE.md` pointing to `@AGENTS.md` when missing).
- `.gitignore` coverage for `.env`.
- `renovate.json` / `.github/renovate.json` JSON validity vs stale `.github/dependabot.yml` (`--fix` writes a minimal `renovate.json` with 7-day `minimumReleaseAge` if no dependency updater is configured).
- `.github/workflows/*.yml` presence.

### `agentsync threads [--db PATH] [--days N] [--stall-minutes N] [--watch D] [--json]`

Inspects T3 Code's SQLite projection store (`~/.t3/userdata/statev2.sqlite` or `state.sqlite`, read-only via `sqlite3`) and reports active, archived, and stale threads (>N days, default `14`), plus database size and per-provider active counts. It also acts as a lightweight session watchdog for:

- active runs with no recorded event activity past `--stall-minutes` (default `30`),
- active low-item subagents past the same threshold,
- threads whose latest two non-queued runs failed consecutively,
- latest runs whose failure mentions provider quota or usage limits.

The output intentionally carries IDs, counts, timestamps, and classifications only — never message or event payload text. `--watch 5m` repeats the read-only inspection for scheduler/systemd use. Gracefully skips when the database or `sqlite3` is absent.

### `agentsync mcp-proxy --upstream URL --allow TOOL[,TOOL...]`

A small stdio-to-Streamable-HTTP MCP profile proxy. It exposes only the allowlisted tools in `tools/list` and locally rejects `tools/call` for anything else, preventing large admin tool catalogs (such as full database-provisioning catalogs) from entering the harness context. It forwards MCP initialize/session/protocol headers, supports upstream SSE or JSON responses, and closes the upstream session when stdio ends.

For Neon-style use, keep the smallest profile explicit, for example:

```bash
agentsync mcp-proxy \
  --upstream https://mcp.neon.tech/mcp \
  --allow run_sql,describe_table_schema,list_projects,get_connection_string \
  --header-env Authorization=NEON_MCP_AUTHORIZATION
```

`--header-env KEY=ENVVAR` and `--header-file KEY=PATH` are repeatable. Prefer them over placing bearer values directly in shell command lines. No upstream response body or credential value is copied into local proxy errors.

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

Stdlib-first. The only external Go dependency is `gopkg.in/yaml.v3`, required to parse the declarative harness manifest.

## License

[Apache-2.0](LICENSE)
