# Install / helper test matrix

Manual and automated scenarios for bash today and `toolkit` as phases land.
Keep this list in sync with the [overview README](README.md) flags and command surface.

Automated coverage today: [`scripts/test_install_layout.sh`](../../scripts/test_install_layout.sh) (legacy migration helpers). Prefer Go tests with a temp `HOME` as `toolkit install` lands (Phase 2).

**Status (2026-11-24):** Phase 2 Go coverage landed for I1–I8, R4, U1–U2 (`cmd/toolkit/internal/install`). R1–R3 rule sync remains bash / Phase 3. H* still Phase 4+.

## Install modes

| # | Scenario | How to run (bash today) | Expect |
|---|----------|-------------------------|--------|
| I1 | Local **link** | `./install.sh --link` from a clone | Assets under `~/.cursor/{commands,skills,agents}/ai-toolkit` are symlinks into the clone; binaries under `~/.cursor/ai-toolkit/` link to `scripts/`; `make cuse` updates the linked binary |
| I2 | Local **copy** | `./install.sh --copy` from a clone | Same layout as I1, but files are copies (not symlinks into the clone) |
| I3 | Online / curl | `sh -c "$(curl -fsSL …/install.sh)"` (no local clone, or copy fallback) | Copy-mode install; `cuse` / `db-query` come from GitHub release assets when not built locally |
| I4 | Re-run unchanged | Run install again with same source commit | Skip; no unnecessary rewrites; `--check` reports skip / up to date |
| I5 | **`--check`** | `./install.sh --check` | Prints install plan; **no** filesystem changes |
| I6 | **`--force`** | `./install.sh --force` | Full reinstall of assets and binaries even when unchanged |
| I7 | Legacy `~/.cursor/ai-toolkit` → `scripts/` | Start with `BIN_TARGET` as a symlink to repo `scripts/` (old layout); run install / migration | `~/.cursor/ai-toolkit` becomes a real directory; `projects.registry`, `install-manifest.json`, `.env` preserved; outbound script/binary links into the clone |
| I8 | Repair missing binaries | Link install, remove a managed binary entry, re-run install | Repair restores missing per-script / binary entries without wiping state |

## Rule sync flags

| # | Scenario | How to run | Expect |
|---|----------|------------|--------|
| R1 | Default sync | Install without `--no-sync-rules` | Registered projects get rule sync when install policy says so (same as today’s `install-rules.sh` behavior) |
| R2 | **`--no-sync-rules`** | `./install.sh --no-sync-rules` | Assets/binaries install; project rule sync is skipped |
| R3 | **`--sync-rules`** | `./install.sh --sync-rules` | Forces sync of registered project rules even when assets are unchanged |
| R4 | Attribution only | `./install.sh --check-attribution` | Prints CLI/IDE attribution status; no install |

## Uninstall

| # | Scenario | How to run | Expect |
|---|----------|------------|--------|
| U1 | Global uninstall | `./uninstall.sh` | Removes global ai-toolkit paths under `~/.cursor/` |
| U2 | Purge project rules | `./uninstall.sh --purge-project-rules` (or equivalent) | Also clears project rule installs tracked by the registry |

## Helper reports (Phase 4+)

These stay on bash until ported. Record expected inputs/outputs when locking `toolkit` parity.

| # | Scenario | Bash today | Future CLI |
|---|----------|------------|------------|
| H1 | Local review | `scripts/review_sum.sh` | `toolkit review` |
| H2 | PR context | `scripts/pr_sum.sh` (+ `gh`) | `toolkit pr` |
| H3 | Release / tag context | `scripts/release_sum.sh` (+ `gh`) | `toolkit release` |
| H4 | Branch audit | `scripts/branch_sum.sh` (+ `gh`, `jq`) | `toolkit branch` |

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
