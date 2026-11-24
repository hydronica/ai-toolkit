# Phase 1 — Catalog and state (`cmd/toolkit/catalog.go`)

Define the rule-stack catalog and the single user state JSON file later phases read, and test them with table-driven `trial` cases. Bash remains the installer.

## Goal

Catalog and state formats are defined and tested. Dual-run still understands today’s bash files. No install or rule behavior changes yet.

SQLite is **not** used for toolkit config. The dataset is small and needs to stay readable (`cat`, editor, diffs).

## Layout

Files in `package main` (extract to `internal/` later only if install/rules packages need to import them):

```text
cmd/toolkit/
  catalog.go       # Manifest + State types, DefaultManifest, Load/SaveState, registry import/write-through
  catalog_test.go  # one Test… per exported symbol; trial rows for each case
```

Do **not** add `types.go`, `errors.go`, or `json.go` kind-splits. Do not add a separate `testdata/` harness unless a fixture is too large to inline.

## In scope

### Rule-stack catalog (baked into Go)

Toolkit uses `DefaultManifest()` in [`cmd/toolkit/catalog.go`](../../cmd/toolkit/catalog.go). It does **not** load `rules/manifest.json` at runtime.

Keep [`rules/manifest.json`](../../rules/manifest.json) and [`rules/manifest.sh`](../../rules/manifest.sh) in sync until Phase 3 (bash still sources the shell file). CI parity is a **trial** row that compares `DefaultManifest()` to loading the JSON (golden matches the shell arrays).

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

### `install-manifest.json` (install + projects)

One user JSON file at `~/.cursor/ai-toolkit/install-manifest.json`. Extend today’s install fields with a `projects` array. Do **not** add `projects.json`. Bash jq only reads known install fields, so the extra key is ignored.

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

Go encodes/decodes it; no `jq`. Two-space indent.

On open (`LoadState`):

1. Read `install-manifest.json` if present.
2. If `projects` is empty and `projects.registry` exists, import rows into the returned `State` (persist on next Save).
3. Until Phase 6, **SaveState** write-through to `projects.registry` so bash `install-rules.sh` still works.

Tests (trial rows):

- Import a fixture `projects.registry` → expected `[]Project`
- Write-through: `State.Projects` → `projects.registry` → expected pipe-delimited golden output
- Round-trip `install-manifest.json` with stable two-space pretty-print

Do not store GitHub tokens in these files.

### CLI

`main.go` already uses `hydronica/go-config` for `-h` / `-version` and subcommand dispatch. Phase 1 does **not** change that. Each subcommand that gains flags (Phase 2+) loads its own flag struct then.

## Out of scope

- Performing installs (Phase 2)
- Deleting `manifest.sh` / stopping registry write-through (Phase 6)
- SQLite `state.db` for install/registry
- `toolkit.toml` user prefs (deferred; see [README.md](README.md) Decision 6)

## Acceptance

- [x] `rules/manifest.json` exists and matches current `manifest.sh` contents.
- [x] CONTRIBUTING “adding a language stack” notes baked-in Go catalog (and that `manifest.json` / `manifest.sh` stay required until Phase 3).
- [x] `cmd/toolkit/catalog.go` exists with `DefaultManifest`, `LoadState`/`SaveState`, and registry import/write-through.
- [x] Import of a fixture `projects.registry` is a `trial` row in `catalog_test.go`.
- [x] Write-through `projects` → `projects.registry` is a `trial` row with golden output.
- [x] Round-trip `install-manifest.json` with stable two-space pretty-print is a `trial` row.
- [x] `DefaultManifest` vs `rules/manifest.json` parity is a `trial` row, and CI runs it (`go -C cmd/toolkit test .`).

## Status (as of 2026-11-24)

**Done.** Landed:

- `DefaultManifest()` baked into `cmd/toolkit/catalog.go`
- Extended `install-manifest.json` schema (`State` + `projects`) with registry import/write-through
- `catalog_test.go` trial coverage for parity, import, write-through, load, and round-trip

## Test plan

Follow [`go-testing.mdc`](../../rules/go-testing.mdc):

1. One `Test…` per exported function (`TestDefaultManifest`, `TestImportRegistry`, `TestWriteRegistry`, `TestLoadState`, `TestSaveState`).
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
