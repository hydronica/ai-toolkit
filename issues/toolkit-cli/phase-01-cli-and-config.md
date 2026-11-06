# Phase 1 — CLI skeleton and config

Add real flag parsing and JSON config. Bash remains the installer.

## Goal

Config formats that later phases read are defined and tested. Dual-run still understands today’s files.

SQLite is **not** used for toolkit config. The dataset is small and needs to stay readable (`cat`, editor, diffs).

## In scope

### `rules/manifest.json`

Replace the *source of truth* for stacks (keep `manifest.sh` generated or dual-maintained until Phase 3).

Proposed shape:

```json
{
  "org_rules": ["agent-behavior.mdc", "docs.mdc"],
  "stacks": {
    "go": {
      "detect": ["go.mod", "go.work"],
      "rules": ["go-standards.mdc", "go-testing.mdc", "go-project-structure.md"]
    }
  }
}
```

Until Phase 3 cutover, either:

- generate `manifest.sh` from JSON in a test, or
- parse both and fail CI if they disagree.

### `install-manifest.json`

Keep the existing schema and path (`~/.cursor/ai-toolkit/install-manifest.json`). Go encodes/decodes it; no `jq`. Pretty-print with two-space indent so hand edits stay easy.

### `projects.json`

Replace the pipe-delimited registry as the Go source of truth:

```json
{
  "projects": [
    {
      "path": "/Users/jane/code/api-service",
      "filter": "auto",
      "mode": "link"
    }
  ]
}
```

Path (proposed): `~/.cursor/ai-toolkit/projects.json`.

On open:

1. If `projects.json` is missing and `projects.registry` exists, import rows.
2. Until Phase 6, **write-through** to `projects.registry` so bash `install-rules.sh` still works.

Do not store GitHub tokens in these files.

### CLI

- Use [`hydronica/go-config`](https://github.com/hydronica/go-config) for `-h` / `-version`, struct-tag flags, and `Args()` (positionals before/after flags). Root peek finds the subcommand; each command `Load`s its own flag struct with `SetOptions(OptFlag)`.
- Shared help text (via `Description`) for every planned subcommand (even if the body is a stub).
- `--json` where `branch_sum.sh` already has it; leave a hook for other reports.

## Out of scope

- Performing installs
- Deleting `manifest.sh`
- SQLite `state.db` for install/registry (revisit only if the project list becomes large and query-heavy)

## Acceptance

- [x] `rules/manifest.json` matches current `manifest.sh` contents.
- [x] Import of a fixture `projects.registry` into `projects.json` is covered by Go tests.
- [x] Write-through round-trip: `projects.json` → `projects.registry` → same logical data.
- [x] Round-trip `install-manifest.json` with stable pretty-print.
- [x] CONTRIBUTING “adding a language stack” notes JSON (and that `manifest.sh` is still required until Phase 3).

## Why JSON, not SQLite

| Need | JSON files | SQLite |
|------|------------|--------|
| Open and edit by hand | Yes | Needs `sqlite3` or a GUI |
| Git diffs (repo catalog) | Clear | Opaque |
| One install snapshot | Natural | Extra schema |
| ~tens of registered projects | Fine | Overkill |
| Concurrent writers | Rare on a laptop | Stronger |

Use the IDE’s SQLite DB only where Cursor already does (attribution paths in `cuse`), not for toolkit config.

## Test plan

- Unit tests for JSON parse, registry import, write-through.
- Golden compare: `manifest.sh` vs `manifest.json` while both exist.
