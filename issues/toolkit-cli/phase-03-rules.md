# Phase 3 — `toolkit rules` (`cmd/toolkit/internal/rules`)

Port `scripts/install-rules.sh` onto `DefaultManifest` and `State.Projects` (`catalog.json`) in a new `internal/rules` package.

## Goal

All rule install/sync/purge/list paths work through `toolkit rules` with the same filters and registry behavior. `toolkit install` sync calls into `internal/rules` instead of bash.

## Layout

```text
cmd/toolkit/internal/rules/
  rules.go          # Install, Sync, List, Purge, Unregister; filter selection
  rules_test.go     # TestSelectFilter, TestInstall, TestSync, TestPurge — trial rows
```

Depends on Phase 1 catalog/state (`DefaultManifest`, `LoadState`/`SaveState`). Extract from `package main` into a shared package if `internal/rules` must import them. Do not duplicate catalog types here.

## In scope

Subcommands (`toolkit rules <verb>`):

| Verb | Today |
|------|--------|
| `install` | default `install-rules.sh` (`--filter`, `--link`, `--copy`, `--project`, `--no-register`, `--dry-run`) |
| `sync` | `--sync-all` |
| `list` | `--list` |
| `unregister` | `--unregister --project` |
| `purge` | `--purge --project` / `--purge-all` |

Preserve:

- Source order: canonical `rules-source` → adjacent repo → cwd clone → remote tarball
- `--filter auto` detection from `DefaultManifest()` stack `detect` files
- Filters: `auto`, `all`, `org`, comma-separated stack names
- Exit error when `auto` finds no stack and no org rules (today’s behavior)
- Register into `catalog.json` `projects` (Go only). Bash dual-run still uses `projects.registry` until Phase 6

## Dual-run

`install-rules.sh` may `exec toolkit rules "$@"` when the binary exists **or** stay independent until Phase 6. Use exec-shim only after the golden table tests pass.

## Out of scope

- Changing Cursor’s project-rule paths (still `.cursor/rules/ai-toolkit/`)
- User-level `~/.cursor/rules/`

## Acceptance

Each row is a **`trial` case** in `rules_test.go`.

- [x] `--filter auto` on a Go project (fixture with `go.mod`) selects org + go rules.
- [x] `--filter auto` on an empty project errors as bash does.
- [x] `--dry-run` prints the same set as bash for fixtures.
- [x] `--sync-all` walks `State.Projects` / registry the same way.
- [x] Purge/unregister semantics unchanged.
- [x] `toolkit install` sync no longer requires `install-rules.sh` logic (shim OK).

## Status (as of 2026-12-01)

**Done.** Catalog types live in `internal/catalog`; `toolkit rules` and install-time `rules.SyncAll` / `rules.PurgeAll` are wired.

## Docs to touch when behavior is ready (not before)

- `commands/install_rules.md`
- `CONTRIBUTING.md` (adding a stack → `DefaultManifest()`)
- `README.md` rule-install section

Leave those on bash paths until Phase 6 unless you dual-document both.

## Test plan

Follow [`go-testing.mdc`](../../rules/go-testing.mdc):

- `TestSelectFilter`: table rows for `auto` (Go project / empty), `all`, `org`, comma list.
- `TestInstall`: link vs copy, dry-run output (golden).
- `TestSync` / `TestPurge` / `TestUnregister`: `State.Projects` in/out (golden `catalog.json`).

Use `t.TempDir()` for project fixtures.
