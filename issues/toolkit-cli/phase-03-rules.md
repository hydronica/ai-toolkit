# Phase 3 — `toolkit rules`

Port `scripts/install-rules.sh` onto `rules/manifest.json` and `projects.json`.

## Goal

All rule install/sync/purge/list paths work through `toolkit rules` with the same filters and registry behavior. `install.sh` / `toolkit install` sync via Go, not bash.

## In scope

Subcommands (names can nest as `toolkit rules <verb>`):

| Verb | Today |
|------|--------|
| `install` | default `install-rules.sh` (`--filter`, `--link`, `--copy`, `--project`, `--no-register`, `--dry-run`) |
| `sync` | `--sync-all` |
| `list` | `--list` |
| `unregister` | `--unregister --project` |
| `purge` | `--purge --project` / `--purge-all` |

Preserve:

- Source order: canonical `rules-source` → adjacent repo → cwd clone → remote tarball
- `--filter auto` detection from `manifest.json` `detect` files
- Filters: `auto`, `all`, `org`, comma-separated stack names
- Exit error when `auto` finds no stack and no org rules (today’s behavior)
- Register into `projects.json` + write-through `projects.registry`

Stop sourcing `manifest.sh` once JSON is the only catalog (keep `manifest.sh` as a generated file or delete in Phase 6).

## Dual-run

`install-rules.sh` can `exec toolkit rules "$@"` when the binary exists **or** remain independent until Phase 6. Prefer exec-shim only after golden tests pass.

## Out of scope

- Changing Cursor’s project-rule paths (still `.cursor/rules/ai-toolkit/`)
- User-level `~/.cursor/rules/`

## Acceptance

- [ ] `--filter auto` on a Go project installs org + go rules.
- [ ] `--dry-run` prints the same set as bash for fixtures.
- [ ] `--sync-all` walks `projects.json` / registry the same way.
- [ ] Purge/unregister semantics unchanged.
- [ ] `toolkit install` sync no longer requires `install-rules.sh` to contain logic (shim OK).

## Docs to touch when behavior is ready (not before)

- `commands/install_rules.md`
- `CONTRIBUTING.md` (adding a stack → JSON)
- `README.md` rule-install section

Leave those on bash paths until Phase 6 unless you dual-document both.

## Test plan

- Table-driven filter selection from `manifest.json`
- Temp project with `go.mod` vs empty project
- Registry import + list + unregister
- Link vs copy of rule files
