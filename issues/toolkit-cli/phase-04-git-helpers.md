# Phase 4 — Git helper subcommands

Port `review_sum`, `pr_sum`, `release_sum`, and `branch_sum` to `toolkit review|pr|release|branch`. GitHub calls may still go through `gh` in this phase.

## Goal

Agents invoke `toolkit pr` (and the others), not `*_sum.sh`. Output sections stay the same so existing command/skill follow-ups keep working. `jq` is not required (`--json` is encoding/json).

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
- Deleting the bash scripts (optional exec-shims: `pr_sum.sh` → `exec toolkit pr "$@"`)

## Dual-run

Keep `scripts/*.sh` as the documented path in commands until a dedicated docs PR (Phase 6) or an early docs dual-list. Implementation can land first with shims so both paths work.

## Acceptance

- [ ] `toolkit review` matches `review_sum.sh` on a fixture repo (section set + key facts).
- [ ] `toolkit pr --no-fetch` runs without network when git data is local; `gh` still used only where the script would.
- [ ] `toolkit branch --json` is valid JSON with the same keys as today (see `branch_sum.sh`).
- [ ] No `jq` on PATH required for JSON output.

## Test plan

- Fake git repos in `t.TempDir()` for merge-base, uncommitted scope, tags.
- Golden files for section headers.
- Do not hit real GitHub in unit tests; mock `gh` later or skip GitHub sections with `GH` stubbed off.
