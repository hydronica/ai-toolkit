# Phase 2 — `toolkit install` (`cmd/toolkit/internal/install`)

Port the `install.sh` / `uninstall.sh` core into `internal/install`. Rule sync is skipped with a warning until Phase 3.

## Goal

`toolkit install` (flagless, catalog-driven) produces the same `~/.cursor/` tree as a typical bash install. Online users can still curl `install.sh`, which keeps doing the work in bash by default (dual-run). Mode comes from `catalog.json` (empty → link for local, copy online).

## Layout

```text
cmd/toolkit/internal/install/
  install.go        # MakePlan, Run, FormatPlan, Uninstall, legacy migration, assets
  release.go        # GitHub release / codeload HTTP
  attribution.go    # Attribution + gh check
  install_test.go   # TestMakePlan, TestRun, TestUninstall, TestAttribution — trial rows
```

Phase 1 catalog/state types live in `package main` (`catalog.go`). `main` maps `State` ↔ `install.Snapshot`; Go never reads `install-manifest.json` / `projects.registry`.

Prefer a temp `HOME` (`t.Setenv`) and real files over a fake FS. HTTP tests override unexported `gitHubAPIBase` / `codeLoadBase` (same package).

## In scope

- `toolkit install` — **no flags**; mode from `catalog.json`
- `toolkit check` — print plan (binary versions shown when binaries skip)
- `toolkit attribution` — CLI/IDE status (`encoding/json`, no `jq`)
- `toolkit uninstall` — `--purge-project-rules` only (Phase 2: warn, skip purge)
- Asset link/copy for `commands`, `skills`, `agents`
- `rules-source`, per-script install into `~/.cursor/ai-toolkit/` (preserve registry, manifest/state, `.env`)
- `ensure_binaries` for `cuse` and `db-query` (local `make` vs GitHub release download)
- Legacy layout migration (symlinked `~/.cursor/ai-toolkit` → `scripts/`)
- `catalog.json` writes via `SaveState`
- Platform detect for release asset names

Rule sync: skipped with warning until Phase 3 (`toolkit rules`).

## Dual-run

- `./install.sh --use-go` or `AI_TOOLKIT_INSTALLER=go` execs `toolkit` (strips bash-only flags).
- `install.sh` calls `ensure_catalog_json` (migrate when `catalog.json` missing) before bash work and before Go dual-run.
- Binary found on PATH, at `~/.cursor/ai-toolkit/toolkit`, or via `go -C cmd/toolkit run`.

## Out of scope

- Native GitHub for attribution CLI/PR counts — port JSON parsing to Go; HTTP waits for Phase 5 if it needs a token.
- Windows installer rewrite; Git Bash remains the curl path.
- Removing bash.
- Writing `catalog.json` on every bash install (missing-only migration).

## Acceptance

Each row below is a **`trial` case** (golden `Expected` on the resulting tree or plan), not a separate test file.

- [x] Copy-mode and link-mode installs match bash for matrix rows I1–I2 (`TestRun`).
- [x] Re-run unchanged → skip; `toolkit check` reports skip (I4, I5) (`TestMakePlan`).
- [x] Catalog `mode` change (link→copy) repairs assets (replaces bash I6 `--force` for Go).
- [x] Repair missing binary entry (I8).
- [x] Legacy symlink migration preserves registry, manifest, `.env` (I7).
- [x] Online copy-mode install downloads `cuse` / `db-query` when not built locally (I3). Unit tests cover the tarball path with a local `httptest` server; a real release download is a manual check.
- [x] `toolkit attribution` / `Attribution` uses `encoding/json`, not `jq` (R4).
- [x] `--use-go` / `AI_TOOLKIT_INSTALLER=go` dual-run path exists in `install.sh` (flagless toolkit).
- [x] `install.sh` creates `catalog.json` when missing via `migrate-to-catalog.sh`.

## Status

**Done** (rule sync skipped with warning until Phase 3; Go writes `catalog.json` only; install is flagless / catalog-driven).

Landed:

- `cmd/toolkit/internal/install/` — MakePlan, Run, Uninstall, legacy migration, online HTTP, Attribution
- `TestMakePlan` / `TestRun` / `TestUninstall` / `TestAttribution` trial coverage
- `main.go` wires subcommands via `LoadState` / `SaveState` + `Snapshot`
- `install.sh` `--use-go` shim + `ensure_catalog_json`

Depends on Phase 1 (`catalog.go` / `SaveState`).

## Test plan

Follow [`go-testing.mdc`](../../rules/go-testing.mdc):

| Test | Cases (trial rows) |
|------|---------------------|
| `TestMakePlan` | skip, install, repair, catalog mode change (I4–I5, I8) |
| `TestRun` | copy and link layouts (I1–I2), legacy migration (I7), online httptest (I3) |
| `TestUninstall` | global paths removed; `--purge-project-rules` (U1–U2) |
| `TestAttribution` | R4 JSON / defaults |

Use `t.Setenv("HOME", …)` and `t.Chdir` into fixture repos. Keep `scripts/test_install_layout.sh` until cutover; it stays a bash-side check.
