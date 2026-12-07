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

## Current layout (keep this)

The repo already has the module and package shape this plan builds on. Phases add files under it; they do not reorganize it.

```text
cmd/toolkit/
  go.mod              # dedicated module (mirrors cmd/cuse)
  main.go             # package main; subcommand dispatch + help text
  catalog.go          # baked-in rule catalog + catalog.json state helpers
  catalog_test.go
  internal/
    install/          # Plan / Run / Uninstall / Attribution (Phase 2)
scripts/
  migrate-to-catalog.sh  # bash files → catalog.json when missing (install.sh calls this)
```

Feature packages under `cmd/toolkit/internal/` are added when a phase needs them (`rules`, `gitreport` including `client.go` for GitHub HTTP). Catalog/state lives in `package main` for now; extract later if another package must import it. Do not create kind-split packages (`types`, `errors`, `util`) or extra `main` packages.

## Rules that shape every phase

These come from [`rules/go-standards.mdc`](../../rules/go-standards.mdc), [`rules/go-testing.mdc`](../../rules/go-testing.mdc), and [`rules/go-project-structure.md`](../../rules/go-project-structure.md):

- **Tests:** each acceptance item that compares against bash or fixture output is a **`trial` row** with golden `Expected` in an existing (or the one new) `Test…` per exported symbol. No parallel harness, nested `t.Run` loops, or per-scenario `_test.go` files.
- **Interfaces:** define only where a real external boundary needs swapping (filesystem, `gh`, HTTP). Consumer-defined and minimal. No interfaces "for testing only."
- **Files:** one primary `.go` file per package until ~1000 lines. Keep types with their methods.
- **Errors:** `fmt.Errorf("context: %w", err)` for wrapped errors; no typed-nil `error` returns.

## Decisions

1. **GitHub in the binary, later.** Phases 0–4 may still use `gh` when a report needs GitHub. Phase 5 talks to the GitHub API from Go so those subcommands no longer require the CLI. Mutating agent steps (`gh pr create`, `gh release create`) stay in command docs until a follow-up adds `toolkit pr create` / `toolkit release create`.
2. **Reuse tokens `gh` already has.** Resolve in order: `GH_PAT`, `GH_TOKEN`, `GITHUB_TOKEN`, then the token stored by `gh` (env / `hosts.yml`). Do not invent a second login in v1. See [Phase 5](phase-05-github-api.md).
3. **New command names.** Skills and commands call `toolkit pr`, `toolkit review`, `toolkit release`, `toolkit branch`, `toolkit rules`, not `pr_sum.sh`. During dual-run, old script paths still work.
4. **Keep `cuse` and `db-query` separate.** Install still builds or downloads them. See [combining-binaries.md](combining-binaries.md); not scheduled.
5. **Config: JSON files, not SQLite.** Bake the rule-stack catalog into `cmd/toolkit/catalog.go` (`DefaultManifest`). Keep `rules/manifest.json` / `manifest.sh` for bash dual-run until Phase 3. Go state is `catalog.json` (install fields + `projects`). Bash keeps writing `install-manifest.json` + `projects.registry`; `install.sh` runs `scripts/migrate-to-catalog.sh` when `catalog.json` is missing (sources unchanged). Files stay `cat`-able and hand-editable.
6. **Catalog-first, minimal flags.** `toolkit install` takes **no flags**; mode and install snapshot come from `catalog.json` (empty `mode` → link for local clones, copy online). Prefer editing `catalog.json` over growing the CLI. Bash `install.sh` keeps its legacy flags for the bash path until Phase 6; `--use-go` strips them and runs flagless `toolkit`. A user-prefs file (`toolkit.toml`) is **deferred**.
7. **Windows.** Keep the Git Bash / WSL curl `install.sh` stub. Also document `go install` for people who have Go. No MSI/native installer in this work.
8. **Dual-run until verified.** Do not delete bash until Go matches. Then convert scripts to shims (`exec toolkit …`) or remove them and update commands/skills in the same change.

## Constraints (unchanged)

1. **`install.sh` remains the public curl entrypoint**, as a thin download/exec stub after cutover:
   ```bash
   sh -c "$(curl -fsSL https://raw.githubusercontent.com/hydronica/ai-toolkit/main/install.sh)"
   ```
2. **Backwards-compatible `~/.cursor/` layout.** Go CLI: `toolkit install` (no flags), `toolkit check`, `toolkit attribution`, `toolkit uninstall [--purge-project-rules]`. Bash `install.sh` may still accept legacy flags on the bash path until Phase 6.
3. **Platforms:** macOS, Linux, Windows via Git Bash / WSL / MSYS (as today).
4. **Curl users do not need Go, Mage, or Make.**
5. **Link-mode contributors:** edit clone → rebuild `cuse` / `db-query` → symlinked binaries on PATH still update.

## Target command surface

```text
toolkit install                  # catalog-driven; no flags
toolkit uninstall [--purge-project-rules]
toolkit check                    # dry-run plan
toolkit attribution

toolkit rules install|sync|list|purge|unregister

toolkit review [flags]           # review_sum.sh
toolkit pr [flags]               # pr_sum.sh
toolkit release [flags]          # release_sum.sh
toolkit branch [flags]           # branch_sum.sh
```

Install `toolkit` to `~/.cursor/ai-toolkit/toolkit` (on PATH with the other binaries). Contributor workflow:

```text
go -C cmd/toolkit run . --help
go -C cmd/toolkit run . install
go -C cmd/toolkit test ./...
# or: make toolkit && make test
```

Optional: `go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest` once the module is published.

## Architecture (end state)

```text
End user (no Go):
  curl install.sh  →  detect OS/arch  →  download toolkit  →  toolkit install
  toolkit pr | review | release | branch | rules …

Contributor (clone):
  go run ./cmd/toolkit install   # link mode when catalog mode empty + local clone
  make / go build for cuse and db-query (unchanged modules)

install.sh (after Phase 6):
  platform detect, download, checksum, exec toolkit install
```

**Still bash until Phase 6:** every `*.sh` CLI. Go is catalog-first (minimal flags); bash may keep a wider flag surface until cutover.

## Config model

| Data | Today | Target |
|------|--------|--------|
| Rule stacks / detect files | `rules/manifest.sh` (sourced) | Baked into `DefaultManifest()` in `cmd/toolkit/catalog.go` (keep JSON/sh for bash until Phase 3) |
| Install snapshot + projects | `install-manifest.json` + `projects.registry` | `catalog.json` is canonical for Go. Bash still writes the two original files; `install.sh` creates `catalog.json` when missing via `migrate-to-catalog.sh` |
| Secrets / env | optional `.env` next to binaries | unchanged; do not put tokens in these files |

JSON is the right store: one install snapshot and a short project list do not benefit from SQLite, and you can inspect or patch them without `sqlite3`. Edit `catalog.json` `mode` (`link`/`copy`) to change install mode; Go never parses the legacy manifest/registry.

`rules/manifest.json` stays in git during dual-run so stack edits remain reviewable PRs alongside the baked-in Go catalog.

## What this does not do

- Mage targets
- Merging `cuse` / `db-query` into `toolkit` (see [combining-binaries.md](combining-binaries.md))
- Replacing `gh pr create` / `gh release create` in agent commands (optional after Phase 5)
- Auto-update daemons; [`../autoupdate.md`](../autoupdate.md) is partly superseded because helpers become one binary instead of new `scripts/*.sh` files

## Status (as of 2026-11-24)

Verified against branch `go-toolkit`. Issue docs previously had acceptance checked off that the tree does not support; those are corrected in each phase file.

| Phase | Status | Notes |
|-------|--------|-------|
| 0 | **Done** | Stub CLI, dedicated module, CI + Make, [test-matrix.md](test-matrix.md) |
| 1 | **Done** | `catalog.go` in `main`: baked-in `DefaultManifest`, `catalog.json` Load/Save, `migrate-to-catalog.sh`, trial tests |
| 2 | **Done** | `internal/install` flagless/catalog-driven install; dual-run `--use-go` + ensure catalog; rule sync warned/skipped until Phase 3 |
| 3–6 | Not started | — |

**Next step:** [Phase 3](phase-03-rules.md) — `toolkit rules` replaces `install-rules.sh`.

## Implementation order

| Phase | Outcome | Docs | Status |
|-------|---------|------|--------|
| 0 | Test matrix, `cmd/toolkit` stub, module layout | [phase-00-baseline.md](phase-00-baseline.md), [test-matrix.md](test-matrix.md) | Done |
| 1 | Baked-in catalog, `catalog.json` state, bash migrate script | [phase-01-cli-and-config.md](phase-01-cli-and-config.md) | Done |
| 2 | `toolkit install` / `check` / `uninstall` / `attribution` (catalog-driven; rule sync skipped until Phase 3) | [phase-02-install.md](phase-02-install.md) | Done |
| 3 | `toolkit rules` replaces `install-rules.sh` logic | [phase-03-rules.md](phase-03-rules.md) | Not started |
| 4 | `review`, then `pr` / `release` / `branch` (GitHub still via `gh` if needed) | [phase-04-git-helpers.md](phase-04-git-helpers.md) | Not started |
| 5 | GitHub HTTP API + shared token resolver; drop `gh`/`jq` for reports | [phase-05-github-api.md](phase-05-github-api.md) | Not started |
| 6 | Thin `install.sh`, `go install`, shims or delete bash, update commands/skills | [phase-06-cutover.md](phase-06-cutover.md) | Not started |

## Related

- [`../autoupdate.md`](../autoupdate.md) — live `scripts/` symlink; less important once helpers are `toolkit` subcommands
- [`../gh_branch_cleanup.md`](../gh_branch_cleanup.md) — `branch_sum.sh` behavior to preserve in `toolkit branch`
