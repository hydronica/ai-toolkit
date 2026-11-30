# Phase 1 — Catalog and state (`cmd/toolkit/catalog.go`)

Define the rule-stack catalog and the single user state JSON file later phases read, and test them with table-driven `trial` cases. Bash remains the installer and still owns `install-manifest.json` + `projects.registry`.

## Goal

Catalog and state formats are defined and tested. Go reads and writes only `catalog.json`. A one-shot bash script merges today’s two files into that format without modifying the originals. No install or rule behavior changes yet.

SQLite is **not** used for toolkit config. The dataset is small and needs to stay readable (`cat`, editor, diffs).

## Layout

Files in `package main` (extract to `internal/` later only if install/rules packages need to import them):

```text
cmd/toolkit/
  catalog.go       # Manifest + State types, DefaultManifest, Load/SaveState
  catalog_test.go  # one Test… per exported symbol; trial rows for each case
scripts/
  migrate-to-catalog.sh  # one-shot: install-manifest + projects.registry → catalog.json
```

Do **not** add `types.go`, `errors.go`, or `json.go` kind-splits. Do not add a separate `testdata/` harness unless a fixture is too large to inline.

## In scope

### Rule-stack catalog (baked into Go)

Toolkit uses `DefaultManifest` in [`cmd/toolkit/catalog.go`](../../cmd/toolkit/catalog.go). It does **not** load `rules/manifest.json` at runtime.

Keep [`rules/manifest.json`](../../rules/manifest.json) and [`rules/manifest.sh`](../../rules/manifest.sh) in sync until Phase 3 (bash still sources the shell file). CI parity is a **trial** row that compares `DefaultManifest` to loading the JSON.

```json
{
  "org_rules": ["agent-behavior.mdc"],
  "stacks": {
    "go": {
      "detect": ["go.mod", "go.work"],
      "rules": ["go-standards.mdc", "go-testing.mdc", "go-project-structure.md"]
    }
  }
}
```

### `catalog.json` (install + projects)

One user JSON file at `~/.cursor/ai-toolkit/catalog.json`. Go encodes/decodes it; no `jq` in the binary. Two-space indent.

```json
{
  "version": "…",
  "commit": "…",
  "source": "local",
  "mode": "link",
  "installed_at": "YYYY-MM-DDTHH:MM:SSZ",
  "binaries": { "cuse": "…", "db-query": "…" },
  "projects": [
    {
      "path": "/Users/jane/code/api-service",
      "filter": "auto",
      "mode": "link"
    }
  ]
}
```

`LoadState` / `SaveState` touch **only** `catalog.json`. They do **not** read or write `install-manifest.json` or `projects.registry`.

### Migration script (bash dual-run)

[`scripts/migrate-to-catalog.sh`](../../scripts/migrate-to-catalog.sh) combines today’s files into `catalog.json`:

1. Read `install-manifest.json` (install fields) if present.
2. Parse `projects.registry` into a `projects` array (skip blanks, comments, malformed rows, invalid modes).
3. Write `catalog.json`. Leave both source files unchanged.
4. Safe to re-run (overwrites `catalog.json` from the current sources).

Requires `jq`. Optional arg: toolkit dir (default `~/.cursor/ai-toolkit`).

Bash install/rules keep using the original two files until cutover. **`install.sh` calls this script when `catalog.json` is missing** (and a manifest or registry exists) so Go dual-run sees prior state.

Do not store GitHub tokens in these files.

### CLI

`main.go` already uses `hydronica/go-config` for `-h` / `-version` and subcommand dispatch. Phase 1 does **not** change that. Each subcommand that gains flags (Phase 2+) loads its own flag struct then.

## Out of scope

- Performing installs (Phase 2)
- Deleting `manifest.sh` / stopping bash use of registry (Phase 6)
- SQLite `state.db` for install/registry
- `toolkit.toml` user prefs (deferred; see [README.md](README.md) Decision 6)
- ~~Auto-running migration from `install.sh`~~ — done in Phase 2 (`ensure_catalog_json` when catalog missing)

## Acceptance

- [x] `rules/manifest.json` exists and matches current `manifest.sh` contents.
- [x] CONTRIBUTING “adding a language stack” notes baked-in Go catalog (and that `manifest.json` / `manifest.sh` stay required until Phase 3).
- [x] `cmd/toolkit/catalog.go` exists with `DefaultManifest`, `LoadState`/`SaveState` for `catalog.json` only.
- [x] Round-trip `catalog.json` with stable two-space pretty-print is a `trial` row.
- [x] `DefaultManifest` vs `rules/manifest.json` parity is a `trial` row, and CI runs it (`go -C cmd/toolkit test .`).
- [x] `scripts/migrate-to-catalog.sh` merges fixture sources into `catalog.json` without modifying them.

## Status (as of 2026-11-24)

**Done** (revised: `catalog.json` only; no Go registry import/write-through).

Landed:

- `DefaultManifest` baked into `cmd/toolkit/catalog.go`
- `State` / `LoadState` / `SaveState` for `~/.cursor/ai-toolkit/catalog.json`
- `scripts/migrate-to-catalog.sh` one-shot merge from bash files
- `catalog_test.go` trial coverage for parity, load, and round-trip

## Test plan

Follow [`go-testing.mdc`](../../rules/go-testing.mdc):

1. One `Test…` per exported function (`TestDefaultManifestMatchesJSON`, `TestLoadState`, `TestSaveState`).
2. Each case is a `trial` row with golden `Input` / `Expected`.
3. Use `trial.Equal` or `trial.EqualOpt` for comparisons; no `reflect.DeepEqual`.
4. Fixtures are inline strings in the table unless they are large.

## Why JSON, not SQLite

| Need | JSON files | SQLite |
|------|------------|--------|
| Open and edit by hand | Yes | Needs `sqlite3` or a GUI |
| Git diffs (repo catalog) | Clear | Opaque |
| One install snapshot | Natural | Extra schema |
| ~tens of registered projects | Fine | Overkill |
| Concurrent writers | Rare on a laptop | Stronger |

Use the IDE’s SQLite DB only where Cursor already does (attribution paths in `cuse`), not for toolkit config.
