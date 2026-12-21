# Install / helper test matrix

Manual and automated scenarios for bash today and `toolkit` as phases land.
Keep this list in sync with the [overview README](README.md) command surface.

Automated coverage today: [`scripts/test_install_layout.sh`](../../scripts/test_install_layout.sh) (shim smoke), Go trials under `cmd/toolkit/internal/install` (incl. `TestEnsureCatalogJSON`), and report trials in `cmd/toolkit/internal/gitreport`.

**Status (Phase 6):** Install I1–I8, R1, R4, U1–U2 via `toolkit` / thin `install.sh`. R2–R3 (`--no-sync-rules` / `--sync-rules`) and I6 (`--force`) removed — use `catalog.json` repair semantics and automatic rule sync on asset changes. Legacy registry: migrate once, in Go, when `projects.registry` exists.

## Install modes

| # | Scenario | How to run (bash today) | Go / notes | Expect |
|---|----------|-------------------------|------------|--------|
| I1 | Local **link** | `toolkit update --yes` from a clone | Empty/link `mode` in `catalog.json` | Assets under `~/.cursor/{commands,skills,agents}/ai-toolkit` are symlinks into the clone; binaries under `~/.cursor/ai-toolkit/` link to `scripts/`; `make cuse` updates the linked binary |
| I2 | Local **copy** | Set `catalog.json` `"mode": "copy"` then `toolkit update --yes` | Same | Same layout as I1, but files are copies (not symlinks into the clone) |
| I3 | Online / curl | `sh -c "$(curl -fsSL …/install.sh)"` (no local clone, or copy fallback) | Same | Copy-mode install; `cuse` / `db-query` come from GitHub release assets when not built locally |
| I4 | Re-run unchanged | Run update again with same source commit | `toolkit update` / `toolkit update --dry-run` | Skip; no unnecessary rewrites; dry-run reports skip / up to date |
| I5 | Dry-run plan | `./install.sh --check` | `toolkit update --dry-run` | Prints update plan (incl. binary versions on skip); **no** filesystem changes |
| I6 | **Repair / mode change** | Change `catalog.json` `"mode"` or break a symlink; `toolkit update --yes` | `TestMakePlan` / `TestRun` | Repairs assets/binaries when layout or mode no longer matches (replaces bash `--force`) |
| I7 | Legacy `~/.cursor/ai-toolkit` → `scripts/` | Start with `BIN_TARGET` as a symlink to repo `scripts/` (old layout); run install / migration | Covered in Go `TestRun` | `~/.cursor/ai-toolkit` becomes a real directory; `projects.registry`, `install-manifest.json`, `.env` preserved; outbound script/binary links into the clone |
| I8 | Repair missing binaries | Link install, remove a managed binary entry, re-run install | Same | Repair restores missing per-script / binary entries without wiping state |

## Rule sync flags

| # | Scenario | How to run | Expect |
|---|----------|------------|--------|
| R1 | Default sync | `toolkit update` when assets change | Registered projects get rule sync via `internal/rules` |
| R2 | *(removed)* | — | Rule sync is automatic on asset install/repair; no disable flag |
| R3 | *(removed)* | — | Same |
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
| 6 | Curl path still satisfies I3 via thin `install.sh` → `toolkit update --yes` |
