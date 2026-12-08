# Install / helper test matrix

Manual and automated scenarios for bash today and `toolkit` as phases land.
Keep this list in sync with the [overview README](README.md) command surface.

Automated coverage today: [`scripts/test_install_layout.sh`](../../scripts/test_install_layout.sh) (legacy migration helpers), Go trials under `cmd/toolkit/internal/install`, and report trials in `cmd/toolkit/internal/gitreport`.

**Status:** Install I1–I5, I7–I8, R4, U1–U2 (`internal/install`). Rules R1 via `toolkit rules` / `install` sync (Phase 3). Reports H1–H4 covered by `gitreport_test.go` / `client_test.go` (Phase 4–5). I6 and R2–R3 remain **bash-only** on `./install.sh` until Phase 6.

## Install modes

| # | Scenario | How to run (bash today) | Go / notes | Expect |
|---|----------|-------------------------|------------|--------|
| I1 | Local **link** | `./install.sh --link` from a clone | `toolkit install` with empty/link `mode` in catalog | Assets under `~/.cursor/{commands,skills,agents}/ai-toolkit` are symlinks into the clone; binaries under `~/.cursor/ai-toolkit/` link to `scripts/`; `make cuse` updates the linked binary |
| I2 | Local **copy** | `./install.sh --copy` from a clone | Set `catalog.json` `"mode": "copy"` then `toolkit install` | Same layout as I1, but files are copies (not symlinks into the clone) |
| I3 | Online / curl | `sh -c "$(curl -fsSL …/install.sh)"` (no local clone, or copy fallback) | Same | Copy-mode install; `cuse` / `db-query` come from GitHub release assets when not built locally |
| I4 | Re-run unchanged | Run install again with same source commit | `toolkit install` / `toolkit check` | Skip; no unnecessary rewrites; check reports skip / up to date |
| I5 | Dry-run plan | `./install.sh --check` | `toolkit check` | Prints install plan (incl. binary versions on skip); **no** filesystem changes |
| I6 | **`--force`** | `./install.sh --force` | **Bash only** until cutover; Go reinstalls when catalog/source identity or layout needs repair | Full reinstall of assets and binaries even when unchanged (bash) |
| I7 | Legacy `~/.cursor/ai-toolkit` → `scripts/` | Start with `BIN_TARGET` as a symlink to repo `scripts/` (old layout); run install / migration | Covered in Go `TestRun` | `~/.cursor/ai-toolkit` becomes a real directory; `projects.registry`, `install-manifest.json`, `.env` preserved; outbound script/binary links into the clone |
| I8 | Repair missing binaries | Link install, remove a managed binary entry, re-run install | Same | Repair restores missing per-script / binary entries without wiping state |

## Rule sync flags

| # | Scenario | How to run | Expect |
|---|----------|------------|--------|
| R1 | Default sync | `./install.sh` or `toolkit install` without `--no-sync-rules` (bash) | Registered projects get rule sync via `toolkit rules` |
| R2 | **`--no-sync-rules`** | `./install.sh --no-sync-rules` | **Bash only** until Phase 6 cutover |
| R3 | **`--sync-rules`** | `./install.sh --sync-rules` | **Bash only** until Phase 6 cutover |
| R4 | Attribution only | `./install.sh --check-attribution` or `toolkit attribution` | Prints CLI/IDE attribution status; no install |

## Uninstall

| # | Scenario | How to run | Expect |
|---|----------|------------|--------|
| U1 | Global uninstall | `./uninstall.sh` | Removes global ai-toolkit paths under `~/.cursor/` |
| U2 | Purge project rules | `./uninstall.sh --purge-project-rules` (or equivalent) | Also clears project rule installs tracked by the registry |

## Helper reports

Prefer `toolkit …`; `scripts/*_sum.sh` are deprecation shims. Reports use a GitHub token (`GH_PAT` / env, or `gh auth token`), not the full `gh` CLI or `jq`.

| # | Scenario | CLI | Automated |
|---|----------|-----|-----------|
| H1 | Local review | `toolkit review` | `TestReview` |
| H2 | PR context | `toolkit pr` | `TestPR` |
| H3 | Release / tag context | `toolkit release` | `TestRelease_sections` |
| H4 | Branch audit | `toolkit branch` (`--json` without jq) | `TestBranch` |

## Platform notes

| Platform | Status |
|----------|--------|
| macOS | Primary; must pass matrix for Phase 2 acceptance |
| Linux | Same as macOS for CI and contributor `go run` / install |
| Windows (Git Bash / WSL / MSYS) | Curl `install.sh` stub remains; full matrix later |

## Phase mapping

| Phase | Matrix rows that must match bash |
|-------|----------------------------------|
| 0 (this doc) | Document only |
| 2 | I1–I8, R1–R4, U1–U2 |
| 3 | R* via `toolkit rules` instead of `install-rules.sh` |
| 4–5 | H1–H4 |
| 6 | Curl path still satisfies I3 via thin `install.sh` → `toolkit install` |
