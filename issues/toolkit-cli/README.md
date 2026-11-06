# `toolkit` CLI: replace bash, `jq`, and (later) `gh`

End state: one Go binary, `toolkit`, owns install, rules, and the Git/GitHub helper reports. Users do not need `jq`. They do not need `gh` for those reports after Phase 5. `cuse` and `db-query` stay separate binaries.

Curl bootstrap stays. Bash scripts stay until every subcommand matches today’s behavior; then they become shims or go away.

## Problem

Today’s surface is split across bash, `jq`, `gh`, Make, and two GoReleaser configs:

| Piece | Role | Extra deps |
|-------|------|------------|
| `install.sh` (~1,150 lines) | Global Cursor assets, binaries, manifest, repair, rule sync | `jq` for the install manifest |
| `uninstall.sh` | Global teardown | — |
| `scripts/install-rules.sh` (~780 lines) | Project rules + `projects.registry` | — |
| `rules/manifest.sh` | Sourced bash arrays (org + stacks) | bash |
| `scripts/review_sum.sh` | PR-ready local review | `git` only |
| `scripts/pr_sum.sh` | PR context, templates | `gh` |
| `scripts/release_sum.sh` | Tag / bump context | `gh` |
| `scripts/branch_sum.sh` | Branch audit | `gh` + `jq` for PR/protection data |
| `Makefile` | Build `cuse` / `db-query` into `scripts/` | Go |
| `cmd/cuse`, `cmd/db-query` | Separate product binaries | own modules + GoReleaser |

Pain: JSON in bash, untestable install paths, and agent commands that fail unless `gh` and `jq` are on PATH.

Mage is **not** part of this plan. Contributors use `go run` / `go test` (optional Makefile forwarders).

## Decisions

1. **GitHub in the binary, later.** Phases 0–4 may still use `gh` when a report needs GitHub. Phase 5 talks to the GitHub API from Go so those subcommands no longer require the CLI. Mutating agent steps (`gh pr create`, `gh release create`) can stay as command docs until a follow-up adds `toolkit pr create` / `toolkit release create`.
2. **Reuse tokens `gh` already has.** Resolve in order: `GH_PAT`, `GH_TOKEN`, `GITHUB_TOKEN`, then the token stored by `gh` (env / `hosts.yml`). Do not invent a second login in v1. See [Phase 5](phase-05-github-api.md).
3. **New command names.** Skills and commands call `toolkit pr`, `toolkit review`, `toolkit release`, `toolkit branch`, `toolkit rules`, not `pr_sum.sh`. During dual-run, old script paths still work.
4. **Keep `cuse` and `db-query` separate.** Install still builds or downloads them. Combining is analyzed in [combining-binaries.md](combining-binaries.md) and is not scheduled.
5. **Config: JSON files, not SQLite.** Ship `rules/manifest.json` in the repo. Keep `install-manifest.json` as today. Replace `projects.registry` with a JSON file (import the pipe-delimited file during dual-run). Files stay `cat`-able and hand-editable.
6. **CLI: config-first + minimal override flags.** User prefs live in `~/.cursor/ai-toolkit/toolkit.toml` (or `.json`) via `hydronica/go-config` (`[install]` mode / force / sync_rules). Subcommands keep a small flag surface (`--link`/`--copy`, `--check`, `--force`, `--sync-rules`/`--no-sync-rules`). Install state stays in separate JSON (`install-manifest.json`, `projects.json`) — not merged into the prefs file.
7. **Windows.** Keep the Git Bash / WSL curl `install.sh` stub. Also document `go install` for people who have Go. No MSI/native installer in this work.
8. **Dual-run until verified.** Do not delete bash until Go matches. Then convert scripts to shims (`exec toolkit …`) or remove them and update commands/skills in the same change.

## Constraints (unchanged)

1. **`install.sh` remains the public curl entrypoint**, as a thin download/exec stub after cutover:
   ```bash
   sh -c "$(curl -fsSL https://raw.githubusercontent.com/hydronica/ai-toolkit/main/install.sh)"
   ```
2. **Backwards-compatible `~/.cursor/` layout** and install flags: `--link`, `--copy`, `--check`, `--force`, `--sync-rules`, `--no-sync-rules`, `--check-attribution`.
3. **Platforms:** macOS, Linux, Windows via Git Bash / WSL / MSYS (as today).
4. **Curl users do not need Go, Mage, or Make.**
5. **Link-mode contributors:** edit clone → rebuild `cuse` / `db-query` → symlinked binaries on PATH still update.

## Target command surface

```text
toolkit install [flags]          # today’s install.sh
toolkit uninstall [flags]        # today’s uninstall.sh
toolkit check                    # install.sh --check
toolkit attribution              # install.sh --check-attribution

toolkit rules install|sync|list|purge|unregister

toolkit review [flags]           # review_sum.sh
toolkit pr [flags]               # pr_sum.sh
toolkit release [flags]          # release_sum.sh
toolkit branch [flags]           # branch_sum.sh
```

Install `toolkit` to `~/.cursor/ai-toolkit/toolkit` (on PATH with the other binaries). Contributor workflow (dedicated module under `cmd/toolkit`):

```text
go -C cmd/toolkit run . --help
go -C cmd/toolkit run . install --link
go -C cmd/toolkit test ./...
# or: make toolkit && make test
```

Optional: `go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest` once the module is published.

## Architecture (end state)

```text
End user (no Go):
  curl install.sh  →  detect OS/arch  →  download toolkit  →  toolkit install [flags]
  toolkit pr | review | release | branch | rules …

Contributor (clone):
  go run ./cmd/toolkit install --link
  make / go build for cuse and db-query (unchanged modules)

install.sh (after Phase 6):
  platform detect, download, checksum, exec toolkit install
```

**Still bash until Phase 6:** every `*.sh` CLI. Go and bash must agree on flags and output for the same job.

## Config model

| Data | Today | Target |
|------|--------|--------|
| Rule stacks / detect files | `rules/manifest.sh` (sourced) | `rules/manifest.json` in git |
| Install snapshot | `~/.cursor/ai-toolkit/install-manifest.json` | same JSON (Go reads/writes it; no `jq`) |
| Project registry | `~/.cursor/ai-toolkit/projects.registry` (`path\|filter\|mode`) | `~/.cursor/ai-toolkit/projects.json` (import pipe file on first run; write both until cutover) |
| Secrets / env | optional `.env` next to binaries | unchanged; do not put tokens in these files |

JSON is the right store: one install snapshot and a short project list do not benefit from SQLite, and you can inspect or patch them without `sqlite3`. Dual-run keeps `projects.registry` until bash is gone.

`rules/manifest.json` stays in git so stack edits remain reviewable PRs.

## What this does not do

- Mage targets
- Merging `cuse` / `db-query` into `toolkit` (see [combining-binaries.md](combining-binaries.md))
- Replacing `gh pr create` / `gh release create` in agent commands (optional after Phase 5)
- Auto-update daemons; [`../autoupdate.md`](../autoupdate.md) is partly superseded because helpers become one binary instead of new `scripts/*.sh` files

## Implementation order

| Phase | Outcome | Docs |
|-------|---------|------|
| 0 | Test matrix, `cmd/toolkit` stub, module layout | [phase-00-baseline.md](phase-00-baseline.md), [test-matrix.md](test-matrix.md) |
| 1 | `go-config` flags, `manifest.json`, `projects.json` + import | [phase-01-cli-and-config.md](phase-01-cli-and-config.md) |
| 2 | `toolkit install` / `check` / `uninstall` parity with bash (may still call `install-rules.sh`) | [phase-02-install.md](phase-02-install.md) |
| 3 | `toolkit rules` replaces `install-rules.sh` logic | [phase-03-rules.md](phase-03-rules.md) |
| 4 | `review`, then `pr` / `release` / `branch` (GitHub still via `gh` if needed) | [phase-04-git-helpers.md](phase-04-git-helpers.md) |
| 5 | GitHub HTTP API + shared token resolver; drop `gh`/`jq` for reports | [phase-05-github-api.md](phase-05-github-api.md) |
| 6 | Thin `install.sh`, `go install`, shims or delete bash, update commands/skills | [phase-06-cutover.md](phase-06-cutover.md) |

## Related

- [`../autoupdate.md`](../autoupdate.md) — live `scripts/` symlink; less important once helpers are `toolkit` subcommands
- [`../gh_branch_cleanup.md`](../gh_branch_cleanup.md) — `branch_sum.sh` behavior to preserve in `toolkit branch`
