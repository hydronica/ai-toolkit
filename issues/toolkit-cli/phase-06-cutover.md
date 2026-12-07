# Phase 6 — Cutover

Bash stops being the implementation. `install.sh` becomes a stub. Commands and skills call `toolkit …`. Scripts become shims or are deleted.

## Goal

Verified dual-run is done. Users curl the same URL. Contributors can `go install`. Windows still uses Git Bash for the stub.

## Layout changes

- `install.sh` shrinks to a download/exec stub (no logic left).
- `scripts/*.sh` CLIs become shims or are removed.
- `rules/manifest.sh` is removed once `rules/manifest.json` is the sole catalog (and CONTRIBUTING is updated to drop the dual-maintain step).
- `cmd/toolkit/` keeps its layout: `main.go` plus `internal/{config,install,rules,gitreport}` (GitHub client in `gitreport/client.go`). No new packages are added for cutover.

## In scope

### `install.sh` stub

~30–80 lines: OS/arch, download matching `toolkit` release (or `go install` documented as an alternative), checksum, `exec toolkit install "$@"`.

Also document:

```bash
go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest
```

(module path as chosen in Phase 0). `go install` does **not** install Cursor assets by itself; users still run `toolkit install`.

### Release

- GoReleaser (or equivalent) for `toolkit` next to `cuse` / `db-query` (three artifacts, not one fat binary).
- Online `ensure_binaries` continues to fetch `cuse` and `db-query` separately.

### Scripts

For each old CLI, pick **shim** or **delete** in one PR per script group after parity:

| Script | Shim example |
|--------|----------------|
| `pr_sum.sh` | `exec "$(dirname "$0")/toolkit" pr "$@"` |
| `review_sum.sh` | `toolkit review` |
| `release_sum.sh` | `toolkit release` |
| `branch_sum.sh` | `toolkit branch` |
| `install-rules.sh` | `toolkit rules …` (map flags) |
| `uninstall.sh` | curl stub → `toolkit uninstall` |

Shims exist so old command markdown and muscle memory do not break. Prefer updating commands/skills to `toolkit` in the same cutover and keeping shims for one release.

### Docs

- `README.md`, `CONTRIBUTING.md`, `commands/*.md`, `skills/**/SKILL.md`
- Drop “install jq / gh for these scripts” except: optional `gh auth login` as a way to *create* the token `toolkit` reuses; creating PRs/releases may still use `gh` until Phase 5b.
- Remove `manifest.sh` if JSON is sole catalog.
- Drop bash `install-manifest.json` / `projects.registry` once bash is gone. Keep `catalog.json` as the canonical, hand-editable file. Migration script can stay for one release then be removed.

### Canonical files (if tests are green)

JSON is canonical. `toolkit check` / `toolkit rules list` should remain enough to inspect state; the files themselves stay readable on disk.

## Out of scope

- Combining `cuse` / `db-query` ([combining-binaries.md](combining-binaries.md))
- Native Windows installer
- Mage

## Acceptance

- [ ] Curl install on a machine without `jq` or `gh` succeeds and `toolkit branch` works given `GH_PAT`.
- [ ] `go install` + `toolkit install --link` works for contributors with Go.
- [ ] Commands/skills reference `toolkit`, not `bash ~/.cursor/ai-toolkit/pr_sum.sh`.
- [ ] CI builds three binaries; tests cover `cmd/toolkit`.
- [ ] Bash implementations are shims or removed; no duplicated logic.

## Status (as of 2026-11-24)

**Not started.** Depends on Phases 1–5 parity and dual-run confidence.

## Rollback

Keep the last bash implementation on a git tag until one stable toolkit release is out. Dual-run flag can remain for a point release if needed.

## Test plan

Full Phase 0 matrix ([test-matrix.md](test-matrix.md)) against **only** the Go installer. Shim smoke tests: `pr_sum.sh --help` exits 0 and forwards to `toolkit pr`. Add those as cases in the existing shell test (`scripts/test_install_layout.sh`) or a `trial` row, not a new harness.
