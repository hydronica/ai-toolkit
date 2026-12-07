# Phase 4 — Git helper subcommands (`cmd/toolkit/internal/gitreport`)

Port `review_sum`, `pr_sum`, `release_sum`, and `branch_sum` into `toolkit review|pr|release|branch`. GitHub calls may still go through `gh` in this phase.

## Goal

Agents invoke `toolkit pr` (and the others), not `*_sum.sh`. Output sections stay the same so existing command/skill follow-ups keep working. `jq` is not required (`--json` uses `encoding/json`).

## Layout

One package for the git-side logic, with one file per report only if a report grows past the line threshold. Start with:

```text
cmd/toolkit/internal/gitreport/
  client.go          # GitHub REST/GraphQL Client, token resolver (see Phase 5)
  git.go             # Git wrapper, remotes, fetch, base ref
  gitreport.go       # Printer, shared helpers
  review|pr|release|branch.go
  gitreport_test.go  # trial rows per report section
```

Each report's entrypoint (`Review`, `PR`, `Release`, `Branch`) is a single exported func that `main.go` calls. Keep `main.go` as dispatch only. Do not add a `reports/` tree of kind-split packages.

GitHub metadata uses `*gitreport.Client` in the same package; skip GitHub sections when `NewClient()` returns nil (no token).

## Command mapping

| New | Old | GitHub in this phase |
|-----|-----|----------------------|
| `toolkit review` | `review_sum.sh` | none |
| `toolkit pr` | `pr_sum.sh` | still `gh` if needed (templates, fork parent, auth check) |
| `toolkit release` | `release_sum.sh` | still `gh` for auth messaging if today’s script requires it |
| `toolkit branch` | `branch_sum.sh` | still `gh` for PR list / protected branches |

Flags stay equivalent (`--base`, `--no-fetch`, `--scope`, `--json`, `--pre-release`, and branch-audit flags).

## In scope

- Git worktree root detection, fetch/prune, fork vs origin/upstream (copy `pr_sum.sh` rules).
- Human-readable `=== Section ===` output matching current scripts closely enough for skills.
- `toolkit branch --json` without `jq`.
- If `gh` is missing: same degrade/error behavior as the scripts **in this phase** (do not implement the full REST client yet).

## Out of scope

- Native GitHub HTTP (Phase 5)
- Replacing `gh pr create` / `gh release create` in `commands/*.md`
- Deleting the bash script paths (done via exec shims: stderr deprecation + `exec toolkit <subcmd>`)

## Dual-run

Keep `scripts/*.sh` as the documented path in commands until Phase 6. Implementation can land first with shims so both paths work.

## Acceptance

Each row is a **`trial` case** with golden output or key facts.

- [ ] `toolkit review` section set and key facts match `review_sum.sh` on a fixture repo.
- [ ] `toolkit pr --no-fetch` runs without network when git data is local; `gh` used only where the script would.
- [ ] `toolkit branch --json` is valid JSON with the same keys as `branch_sum.sh`.
- [ ] No `jq` on PATH required for JSON output.

## Status (as of 2026-12-02)

**In progress.** `cmd/toolkit/internal/gitreport/` implements `Review`, `PR`, `Release`, and `Branch`; `main_report.go` wires flags. Bash scripts remain the documented path until Phase 6.

## Test plan

Follow [`go-testing.mdc`](../../rules/go-testing.mdc):

- Fake git repos in `t.TempDir()` for merge-base, uncommitted scope, tags.
- One `Test…` per report entrypoint; each section/fact is a `trial` row with golden `Expected`.
- Do not hit real GitHub in unit tests. Skip GitHub sections when `gh` is stubbed off.
