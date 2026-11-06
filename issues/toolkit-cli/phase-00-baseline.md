# Phase 0 — Baseline

Lock current behavior and add an empty `toolkit` command so later phases have a place to land.

## Goal

You can run `go run ./cmd/toolkit -h` (or equivalent) and you have a written matrix of install/helper scenarios. No user-facing behavior change.

## In scope

- Document the manual test matrix (link/copy, local/online, `--check`, `--force`, legacy `~/.cursor/ai-toolkit` → `scripts/` migration, rule sync flags).
- Choose module layout for `cmd/toolkit` (own `go.mod` like `cmd/cuse`, vs a repo-root module). Prefer a **dedicated `cmd/toolkit/go.mod`** so `cuse` / `db-query` stay untouched.
- Stub `main` with version ldflag and subcommand placeholders that print “not implemented”.
- Wire `go test ./cmd/toolkit/...` in CI next to the existing tool tests (may be a no-op test).
- Optional: Makefile target `toolkit` that writes `scripts/toolkit` the same way `cuse` is built — only if it does not complicate Phase 2.

## Out of scope

- Porting install or scripts
- GoReleaser for `toolkit`
- Changing `rules/manifest.sh`

## Acceptance

- [x] Test matrix lives in this folder or `CONTRIBUTING.md` and lists the scenarios in the overview README.
- [x] `go run ./cmd/toolkit` builds on macOS/Linux (Windows Git Bash later).
- [x] Existing `install.sh` / scripts / `make test` still pass.

## Notes

Keep the stub flags aligned with the target surface in [README.md](README.md) so Phase 2 does not rename commands.

## Test plan

- `go -C cmd/toolkit test ./...` (or `make test`)
- Unchanged: `scripts/test_install_layout.sh` and existing `cuse` / `db-query` tests

## Done (Phase 0)

- Matrix: [test-matrix.md](test-matrix.md)
- Module: `cmd/toolkit/go.mod` (dedicated; mirrors `cuse`)
- Stub: `go -C cmd/toolkit run . --help` — subcommands print `not implemented`
- CI: `.github/workflows/test.yml` matrix includes `toolkit`
- Make: `make toolkit` → `scripts/toolkit`
