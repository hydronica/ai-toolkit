# Phase 6 — Cutover

Bash stops being the implementation. `install.sh` becomes a stub. Commands and skills call `toolkit …`. Scripts become shims or are deleted.

## Goal

Verified dual-run is done. Users curl the same URL. Contributors can `go install`. Windows still uses Git Bash for the stub.

## Layout changes

- `install.sh` shrinks to a download/exec stub (no logic left).
- `scripts/*_sum.sh` remain deprecation shims; `install-rules.sh` removed (use `toolkit rules` only).
- `rules/manifest.sh` and `rules/manifest.json` removed; `DefaultManifest()` in Go is canonical.
- `cmd/toolkit/` keeps its layout: `main.go` plus `internal/{catalog,install,rules,gitreport}`. No new packages for cutover.

## In scope

### `install.sh` stub

~30–80 lines: OS/arch, download matching `toolkit` release (or `go install` documented as an alternative), checksum, `exec toolkit install "$@"`.

Also document:

```bash
go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest
```

(module path as chosen in Phase 0). `go install` does **not** install Cursor assets by itself; users still run `toolkit install`.

### Release

- GoReleaser for `toolkit` next to `cuse` / `db-query` (three artifacts, not one fat binary).
- Online `ensure_binaries` continues to fetch `cuse` and `db-query` separately.

### Scripts

| Script | Cutover |
|--------|---------|
| `pr_sum.sh` / `review_sum.sh` / `release_sum.sh` / `branch_sum.sh` | Shims → `toolkit` |
| `install-rules.sh` | **Deleted** — `toolkit rules` only |
| `uninstall.sh` | Stub → `toolkit uninstall` |
| `migrate-to-catalog.sh` | Kept; Go runs it once when legacy registry exists |

### Docs

- `README.md`, `CONTRIBUTING.md`, `commands/*.md`, `skills/**/SKILL.md`, `docs/cursor.md`
- Token env or optional `gh auth login` for reports; `gh pr create` / `gh release create` unchanged in command docs.
- `catalog.json` canonical; legacy `projects.registry` → `catalog.json` via migrate script when jq is present.

## Out of scope

- Combining `cuse` / `db-query` ([combining-binaries.md](combining-binaries.md))
- Native Windows installer
- Mage

## Acceptance

- [ ] Curl install on a machine **without legacy `projects.registry`** and without `jq` or `gh` succeeds; `toolkit branch` works with `GH_PAT` (after first `toolkit` release is published).
- [ ] `go install` + `toolkit install` from a local clone (link via empty `catalog.json` mode) works for contributors with Go.
- [x] Commands/skills reference `toolkit`, not `bash ~/.cursor/ai-toolkit/pr_sum.sh`.
- [x] CI builds three binaries; tests cover `cmd/toolkit`.
- [x] Bash implementations are shims or removed; no duplicated install/rules logic.

## Status (as of 2026-12-11)

**Done** on branch `go-toolkit` (pending first published `toolkit` release asset for curl-only users).

Landed: thin `install.sh` / `uninstall.sh`, deleted `install-rules.sh` and `rules/manifest.{sh,json}`, GoReleaser for `toolkit`, doc sweep, `EnsureCatalogJSON` in `toolkit install`, shim smoke tests in `scripts/test_install_layout.sh`.

## Rollback

Tag the parent commit before merge as `pre-toolkit-cutover` if you need the full bash installer. Dual-run (`--use-go`) is removed with the stub.

## Test plan

Full matrix ([test-matrix.md](test-matrix.md)) against the Go installer. Shim smoke: `scripts/pr_sum.sh -help` → `toolkit pr`. `TestEnsureCatalogJSON` + `TestRun` in `install_test.go`.