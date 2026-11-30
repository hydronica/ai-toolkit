# Phase 2 — `toolkit install` (`cmd/toolkit/internal/install`)

Port the `install.sh` / `uninstall.sh` core into `internal/install`. Rule sync may still exec `install-rules.sh` until Phase 3.

## Goal

`toolkit install` with the current flags produces the same `~/.cursor/` tree as `install.sh`. Online users can still curl `install.sh`, which keeps doing the work in bash by default (dual-run).

## Layout

`cmd/toolkit/internal/install/` already exists (empty). Land the feature here. Start with one primary file; split by type only past ~600 lines.

```text
cmd/toolkit/internal/install/
  install.go        # Plan, Run, legacy migration, asset link/copy
  install_test.go   # TestPlan, TestInstallRun, TestUninstall — trial rows per scenario
```

Phase 1 catalog/state types live in `package main` (`catalog.go`) today. Prefer calling those helpers from `main` when wiring subcommands; if `internal/install` must own Load/Save, extract catalog into a shared package then — do not duplicate JSON structs.

Filesystem and `gh` access are the only real boundaries. Declare a small interface **in `install` (the consumer)** only if a test needs to swap the filesystem; prefer a temp `HOME` (`t.TempDir()`) and real files over a fake FS.

## In scope

- `toolkit install` — `--link`, `--copy`, `--check`, `--force`, `--sync-rules`, `--no-sync-rules`
- `toolkit check` — same as `--check`
- `toolkit attribution` — same as `--check-attribution` (may still use `sqlite3` for IDE paths as `cuse` does; no `jq`)
- `toolkit uninstall` — `--purge-project-rules`
- Asset link/copy for `commands`, `skills`, `agents`
- `rules-source`, per-script install into `~/.cursor/ai-toolkit/` (preserve registry, manifest/state, `.env`)
- `ensure_binaries` for `cuse` and `db-query` (local `make`/`go build` vs GitHub release download)
- Legacy layout migration (symlinked `~/.cursor/ai-toolkit` → `scripts/`)
- `catalog.json` writes via `SaveState` (install fields + `projects`). Bash dual-run still writes `install-manifest.json`; run `scripts/migrate-to-catalog.sh` when Go needs existing bash state
- Platform detect for release asset names (as `install.sh` today)

Rule sync: subprocess `bash …/install-rules.sh --sync-all` until Phase 3.

## Dual-run

- Add `./install.sh --use-go` or `AI_TOOLKIT_INSTALLER=go` to exec `toolkit install` for the same argv. Default stays bash.
- The binary is found on PATH, at `~/.cursor/ai-toolkit/toolkit`, or via `go -C cmd/toolkit run`.
- Do not shrink `install.sh` to a stub yet (Phase 6).

## Out of scope

- Native GitHub for attribution CLI/PR counts — port JSON parsing to Go; HTTP waits for Phase 5 if it needs a token.
- Windows installer rewrite; Git Bash remains the curl path.
- Removing bash.

## Acceptance

Each row below is a **`trial` case** (golden `Expected` on the resulting tree or plan), not a separate test file.

- [x] Copy-mode and link-mode installs match bash for matrix rows I1–I2 (`TestInstallRun`).
- [x] Re-run unchanged → skip; `--check` reports skip (I4, I5) (`TestPlan`).
- [x] `--force` reinstalls (I6).
- [x] Repair missing binary entry (I8).
- [x] Legacy symlink migration preserves registry, manifest, `.env` (I7).
- [x] Online copy-mode install downloads `cuse` / `db-query` when not built locally (I3). Unit tests cover the tarball path with a local `httptest` server; a real release download is a manual check.
- [x] `toolkit attribution` / `CheckAttribution` uses `encoding/json`, not `jq` (R4).
- [x] `--use-go` / `AI_TOOLKIT_INSTALLER=go` dual-run path exists in `install.sh`.

## Status (as of 2026-11-24)

**Done** (rule sync skipped with warning until Phase 3; Go writes `catalog.json` only).

Landed:

- `cmd/toolkit/internal/install/` — Plan, Run, Uninstall, legacy migration, online HTTP, attribution
- `TestPlan` / `TestInstallRun` / `TestUninstall` / `TestCheckAttribution` trial coverage
- `main.go` wires `install|check|uninstall|attribution` via `LoadState` / `SaveState`
- `install.sh` `--use-go` / `AI_TOOLKIT_INSTALLER=go` dual-run shim

Depends on Phase 1 (`catalog.go` / `SaveState`).

## Test plan

Follow [`go-testing.mdc`](../../rules/go-testing.mdc):

| Test | Cases (trial rows) |
|------|---------------------|
| `TestPlan` | skip, install, repair, `--force` (I4–I6, I8) |
| `TestInstallRun` | copy and link layouts (I1–I2), legacy migration (I7) |
| `TestUninstall` | global paths removed; `--purge-project-rules` (U1–U2) |

Use `t.TempDir()` as `HOME`. Keep `scripts/test_install_layout.sh` until cutover; it stays a bash-side check.
