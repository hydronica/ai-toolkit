# Phase 0 — Baseline

Lock current behavior and add an empty `toolkit` command so later phases have a place to land.

## Goal

You can run `go run ./cmd/toolkit -h` and you have a written matrix of install/helper scenarios. No user-facing behavior change.

## Layout (as built)

```text
cmd/toolkit/
  go.mod              # dedicated module, mirrors cmd/cuse
  go.sum
  main.go             # version ldflag, help text, subcommand stubs
  internal/
    install/          # empty placeholder for Phase 2
```

## In scope

- Document the manual test matrix ([test-matrix.md](test-matrix.md)).
- Choose module layout for `cmd/toolkit`: dedicated `cmd/toolkit/go.mod` so `cuse` / `db-query` stay untouched.
- Stub `main` with version ldflag and subcommand placeholders that print “Not implemented”.
- Wire `go test` for `cmd/toolkit` in CI (`.github/workflows/test.yml` matrix includes `toolkit`).
- `make toolkit` writes `$(GOBIN)/toolkit` the same way `cuse` is built.

## Out of scope

- Porting install or scripts
- GoReleaser for `toolkit`
- Changing `rules/manifest.sh`

## Acceptance

- [x] Test matrix lives in this folder and lists the scenarios in the overview README.
- [x] `go run ./cmd/toolkit` builds on macOS/Linux (Windows Git Bash later).
- [x] Existing `install.sh` / scripts / `make test` still pass.

## Status (as of 2026-11-24)

**Done.** Verified on `go-toolkit`:

- Matrix: [test-matrix.md](test-matrix.md)
- Module: `cmd/toolkit/go.mod` (dedicated; mirrors `cuse`)
- Stub: `go -C cmd/toolkit run . --help` — subcommands print `Not implemented`
- CI: `.github/workflows/test.yml` matrix includes `toolkit`
- Make: `make toolkit`

## Notes

Keep the stub flags aligned with the target surface in [README.md](README.md) so Phase 2 does not rename commands.

## Test plan

- `go -C cmd/toolkit test ./...` (or `make test`)
- Unchanged: `scripts/test_install_layout.sh` and existing `cuse` / `db-query` tests
