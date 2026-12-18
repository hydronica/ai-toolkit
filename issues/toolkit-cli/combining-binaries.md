# Combining `toolkit`, `cuse`, and `db-query`

**Decision: do not combine.** This note is how you would do it later and what you would pay for it.

## What exists today

| Binary | Module | Typical deps | Release |
|--------|--------|----------------|---------|
| `cuse` | `cmd/cuse` | chromedp, modernc sqlite | `cuse_{ver}_{os}_{arch}` |
| `db-query` | `cmd/db-query` | BigQuery, pgx, mongo, Oracle, MCP, sqlite | `db-query_{ver}_{os}_{arch}` |
| `toolkit` (planned) | `cmd/toolkit` | git, zip/tar, HTTP, encoding/json | third artifact |

Install already treats `cuse` and `db-query` as **managed product binaries** with their own versions recorded on the install snapshot.

## Why keep them separate

1. **Binary size and CVE surface.** `db-query` pulls cloud and DB drivers. Every `toolkit install` user would download that if it were one artifact. Install and `toolkit pr` should stay small.
2. **Release cadence.** Cursor helper bugs should not force a `db-query` rebuild (and the reverse).
3. **Module isolation.** Two `go.mod` trees already exist; a fat main would be a workspace or a mega-module and a large dependency unification (`go 1.26` vs `1.26.4`, two sqlite versions).
4. **PATH and docs.** Skills talk about `cuse` and `db-query` by name. Subcommands would be `toolkit cuse` / `toolkit db-query` or hidden aliases — more migration than benefit.
5. **Link-mode rebuilds.** Contributors run `make cuse` and expect that file to change. A single binary means every small Go change relinks chromedp + BigQuery.

## If you combined them later

### Shape

```text
toolkit                 # default: install / rules / git helpers
toolkit cuse …          # or argv0 detection
toolkit db-query …
```

Implementation options:

| Approach | How | Cost |
|----------|-----|------|
| A. One `main` importing both | `cmd/all/main.go` switches on `os.Args[0]` or first flag | Single GoReleaser build; largest binary; slowest compile |
| B. `go.work` + same as A | Keep separate modules, one cmd that requires both | Still one fat link |
| C. Wrapper only | Tiny `toolkit` execs sibling `cuse` / `db-query` | Not a real combine; what install already does |
| D. Build tags | `toolkit` without DB drivers unless `-tags dbquery` | Two artifacts again, with extra complexity |

A/B are the only true single-binary options.

### Install consequences

- `ensure_binaries` downloads **one** file instead of three.
- Version field is one toolkit version; you lose independent `binaries.cuse` / `binaries.db-query` unless you embed three version strings in one binary (awkward).
- Link mode: one symlink `~/.cursor/ai-toolkit/toolkit`; drop `cuse` and `db-query` names or add extra symlinks to the same inode (`ln -s toolkit cuse`) plus `argv0` dispatch.

### Testing and CI

- `go test` for db-query `-race` would run as part of the mega module or still in `cmd/db-query` — you would keep separate tests anyway.
- Release workflow today runs GoReleaser twice (`append` for db-query). One config simplifies YAML; build time and artifact size go up.

### When combining might be worth it

- You want a single `go install` that also gives query + cursor login.
- You accept 50MB+ binaries and coupled versions.
- You add argv0 symlinks so existing `cuse` docs keep working.

Until then, Phase 2 should keep **three** release names and record their versions separately in `install-manifest.json`.
