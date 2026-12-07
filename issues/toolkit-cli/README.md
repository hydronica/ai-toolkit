# Toolkit CLI switchover

Replace bash helpers, `jq`, and `gh` (for reports) with one Go binary: `toolkit`. `cuse` and `db-query` stay separate binaries. Curl `install.sh` remains the public entrypoint until Phase 6 shrinks it to a download stub.

## Status

Last verified: **2026-12-07** (branch `go-toolkit`).

| Phase | Status | Notes |
|-------|--------|--------|
| [0 — baseline](phase-00-baseline.md) | Done | Module layout, CI, [test matrix](test-matrix.md) |
| [1 — catalog](phase-01-cli-and-config.md) | Done | `internal/catalog`, `catalog.json`, migrate script |
| [2 — install](phase-02-install.md) | Done | Flagless `install` / `check` / `uninstall` / `attribution` |
| [3 — rules](phase-03-rules.md) | Done | `toolkit rules`; install sync uses `internal/rules` |
| [4 — git helpers](phase-04-git-helpers.md) | In progress | Reports implemented; golden parity tests still open |
| [5 — GitHub API](phase-05-github-api.md) | Done (reports) | `gitreport.Client`; no `gh`/`jq` on report paths |
| [6 — cutover](phase-06-cutover.md) | Not started | Thin `install.sh`, doc updates, delete duplicate bash |

**Next:** Finish Phase 4 acceptance trials, then Phase 6 (shims for `install-rules.sh` / full `install.sh` cutover are not done yet).

### What still runs bash

| Piece | Today |
|-------|--------|
| `install.sh` | Full installer; `--use-go` or `AI_TOOLKIT_INSTALLER=go` execs flagless `toolkit install` |
| `install-rules.sh` | Full implementation (~780 lines); use `toolkit rules` directly |
| `uninstall.sh` | Bash teardown |
| `scripts/*_sum.sh` | **Shims** — deprecation line on stderr, then `exec toolkit …` |
| `migrate-to-catalog.sh` | Creates `catalog.json` from legacy JSON (needs `jq`) while bash owns install |

Helper reports (`review`, `pr`, `release`, `branch`) are implemented in Go. Prefer `toolkit` over the shims.

## Command surface

```text
toolkit install                  # catalog-driven; no flags
toolkit uninstall [--purge-project-rules]
toolkit check                    # dry-run plan
toolkit attribution

toolkit rules install|sync|list|purge|unregister

toolkit review [flags]           # was review_sum.sh
toolkit pr [flags]               # was pr_sum.sh
toolkit release [flags]          # was release_sum.sh
toolkit branch [flags]           # was branch_sum.sh
```

Install path: `~/.cursor/ai-toolkit/toolkit` (with `cuse` / `db-query`).

### Contributor workflow

```bash
go -C cmd/toolkit run . --help
go -C cmd/toolkit run . install
go -C cmd/toolkit test ./...
# or: make toolkit && make test
```

Optional after publish: `go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest` (still run `toolkit install` for Cursor assets).

## Problem

Install and Git helper logic is split across bash, `jq`, `gh`, Make, and two Go binaries:

| Piece | Role | Extra deps |
|-------|------|------------|
| `install.sh` | Global Cursor assets, binaries, manifest, repair | `jq` for legacy manifest paths |
| `install-rules.sh` | Project rules + registry | — |
| `*_sum.sh` | PR / review / release / branch reports | was `gh` + `jq` (Go reports do not) |
| `cmd/cuse`, `cmd/db-query` | Product binaries | own modules + GoReleaser |

Mage is out of scope. Use `go run`, `go test`, and optional Makefile targets.

## Repo layout

```text
cmd/toolkit/
  go.mod
  main.go, main_report.go     # dispatch only
  internal/
    catalog/                  # DefaultManifest, catalog.json Load/Save
    install/                  # Plan / Run / Uninstall / Attribution
    rules/                    # install | sync | list | purge | unregister
    gitreport/                # review | pr | release | branch + client.go
    remote/                   # GitHub download URLs for online install
    archive/                  # tarball helpers
scripts/
  migrate-to-catalog.sh       # legacy → catalog.json (dual-run)
  *_sum.sh                    # shims → toolkit (Phase 4+)
```

Add files under existing packages. Do not split into kind packages (`types`, `util`) or extra `main` packages. See [go-project-structure.md](../../rules/go-project-structure.md).

### Engineering rules (all phases)

From [go-standards.mdc](../../rules/go-standards.mdc), [go-testing.mdc](../../rules/go-testing.mdc):

- Acceptance comparisons → **`trial` rows** with golden `Expected` in one `Test…` per symbol.
- Interfaces only at real boundaries (filesystem, HTTP). No test-only interfaces.
- One primary `.go` file per package until ~1000 lines.
- Wrap errors: `fmt.Errorf("context: %w", err)`.

## Decisions

| Topic | Choice |
|-------|--------|
| GitHub for reports | HTTP client in `gitreport` (Phase 5). Mutating `gh pr create` / `gh release create` stay in command docs until optional Phase 5b. |
| Tokens | Order: `GH_PAT`, `GH_TOKEN`, `GITHUB_TOKEN`, `~/.config/gh/hosts.yml`, optional `gh auth token`. No second login flow in v1. |
| Command names | Skills/commands target `toolkit …`, not `*_sum.sh`. Shims preserve old paths until Phase 6 doc sweep. |
| `cuse` / `db-query` | Separate binaries; see [combining-binaries.md](combining-binaries.md). |
| Config | `catalog.json` is canonical for Go (`link` / `copy` via `"mode"`). Bash still writes `install-manifest.json` + `projects.registry` until Phase 6. |
| CLI flags | `toolkit install` has **no flags**; edit `catalog.json` instead. Bash `install.sh` keeps legacy flags until Phase 6. `toolkit.toml` deferred. |
| Windows | Git Bash / WSL curl stub; document `go install` for Go users. No MSI in this work. |
| Cutover | Dual-run until parity; then shims or delete bash in the same change as command/skill updates. |

## Constraints

1. **Curl entrypoint** (unchanged URL) until Phase 6 stub:
   ```bash
   sh -c "$(curl -fsSL https://raw.githubusercontent.com/hydronica/ai-toolkit/main/install.sh)"
   ```
2. **Layout:** `~/.cursor/` paths stay compatible with today’s installs.
3. **Platforms:** macOS, Linux, Windows via Git Bash / WSL / MSYS.
4. **Curl users** do not need Go, Mage, or Make on the install path.
5. **Link-mode contributors:** edit clone → rebuild `cuse` / `db-query` → symlinks on PATH still update.

## Config model

| Data | Bash (dual-run) | Go (`toolkit`) |
|------|-----------------|----------------|
| Rule stacks | `rules/manifest.sh` + `manifest.json` | `catalog.DefaultManifest()`; keep JSON/sh for bash until Phase 6 |
| Install + projects | `install-manifest.json`, `projects.registry` | `catalog.json` only |
| Secrets | `.env` next to binaries | unchanged; never store tokens in catalog files |

`install.sh` runs `migrate-to-catalog.sh` when `catalog.json` is missing. Edit `"mode"` in `catalog.json` to switch link vs copy.

## End state (Phase 6)

```text
End user (no Go):
  curl install.sh  →  download toolkit  →  toolkit install
  toolkit pr | review | release | branch | rules …

Contributor (clone):
  toolkit install          # link when mode empty + local clone
  make cuse db-query       # unchanged modules
```

`install.sh` becomes platform detect, download, checksum, `exec toolkit install`.

## Out of scope

- Mage targets
- Merging `cuse` / `db-query` into `toolkit`
- Replacing `gh pr create` / `gh release create` in agent commands (optional later)
- Auto-update daemons — [../autoupdate.md](../autoupdate.md) is partly superseded once helpers live in one binary

## Related

- [test-matrix.md](test-matrix.md) — install and helper scenarios (some rows lag Phase 3+; update as cutover nears)
- [../autoupdate.md](../autoupdate.md)
- [../gh_branch_cleanup.md](../gh_branch_cleanup.md) — behavior to preserve in `toolkit branch`