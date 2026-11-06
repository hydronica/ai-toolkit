# Phase 2 — `toolkit install`

Port `install.sh` / `uninstall.sh` core into Go. Rule *sync* may still exec `install-rules.sh` until Phase 3.

## Goal

`toolkit install` with the current flags produces the same `~/.cursor/` tree as `install.sh`. Online users can still curl `install.sh`, which may call the binary when present or keep doing the work in bash (dual-run).

## In scope

- `toolkit install` — `--link`, `--copy`, `--check`, `--force`, `--sync-rules`, `--no-sync-rules`
- `toolkit check` — same as `--check`
- `toolkit attribution` — same as `--check-attribution` (may still use `sqlite3` for IDE paths as `cuse` does; no `jq`)
- `toolkit uninstall` — `--purge-project-rules`
- Asset link/copy for `commands`, `skills`, `agents`
- `rules-source`, per-script install into `~/.cursor/ai-toolkit/` (preserve registry, manifest/state, `.env`)
- `ensure_binaries` for `cuse` and `db-query` (local `make`/`go build` vs GitHub release download)
- Legacy layout migration (symlinked `~/.cursor/ai-toolkit` → `scripts/`)
- `install-manifest.json` and `projects.json` writes from Phase 1
- Platform detect for release asset names (as `install.sh` today)

Rule sync: subprocess `bash …/install-rules.sh --sync-all` unless Phase 3 is already done.

## Dual-run

- If `~/.cursor/ai-toolkit/toolkit` exists, `install.sh` **may** `exec` it for the same argv (feature-flag or “binary newer than X”). Until that is trusted, keep bash as default and add `./install.sh --use-go` or `AI_TOOLKIT_INSTALLER=go` for dogfooding.
- Do not shrink `install.sh` to a stub yet (that is Phase 6).

## Out of scope

- Native GitHub for attribution CLI/PR counts if that path uses `gh`/`jq` today — port JSON parsing to Go; HTTP can wait for Phase 5 if it needs a token.
- Windows installer rewrite; Git Bash remains the curl path.
- Removing bash.

## Acceptance

- [x] Fresh copy-mode and link-mode installs match bash on the test matrix (Phase 0) — covered by `TestInstallRun` (I1–I8) under `cmd/toolkit/internal/install`.
- [x] `--check` skip/install/repair semantics match — `TestPlan` + dry-run path.
- [x] `--force` reinstalls.
- [x] Legacy symlink migration preserves registry, manifest, `.env`.
- [x] Online install still downloads `cuse` / `db-query` release binaries when Go is not used to build them (I3 tarball path partial in unit tests; use `./install.sh --use-go` for dogfood).
- [x] Attribution no longer requires `jq` (`CheckAttribution` uses `encoding/json`).

Dogfood: `./install.sh --use-go` or `AI_TOOLKIT_INSTALLER=go` execs `toolkit install` when the binary is on PATH or at `~/.cursor/ai-toolkit/toolkit` / `go -C cmd/toolkit run`.

## Test plan

| Scenario | Expect |
|----------|--------|
| Curl / copy | Assets under `~/.cursor/`, state written |
| Local `--link` | Symlinks to clone; `make cuse` updates linked binary |
| Re-run unchanged | Skip (`check` shows skip) |
| `--force` | Full reinstall |
| Legacy layout | Migration |
| `--no-sync-rules` / `--sync-rules` | Same as bash (still `install-rules.sh`) |
| `toolkit uninstall` | Removes global paths; optional purge |

Prefer Go tests with temp `HOME` over more bash fixtures. Keep `scripts/test_install_layout.sh` until cutover; point it at shared expected paths.
