# Phase 5 — GitHub API (`cmd/toolkit/internal/gitreport/client.go`)

Reports talk to GitHub over HTTP. Users do not need `gh` or `jq` for `toolkit pr`, `toolkit release`, or `toolkit branch`.

Mutating flows (`gh pr create`, `gh release create`) stay in command markdown until a later optional phase.

## Goal

One token resolver and a small GitHub client used by the helper subcommands. Auth failures print how to set a token or run `gh auth login`, so `gh` users keep working without installing `gh` *for toolkit*.

## Layout

```text
cmd/toolkit/internal/gitreport/
  client.go         # Client (REST/GraphQL), pagination, token resolver
  client_test.go    # trial rows for token precedence and API fixtures
```

The GitHub client lives in **`package gitreport`** (not a separate `internal/github` tree). Do not split token/client into extra files unless `client.go` passes ~1000 lines.

Report entrypoints take `*Client`; methods are nil-safe. Tests use `httptest.Server`, not a hand-rolled fake client. `install` is unchanged.

## Token resolution (in order)

1. `GH_PAT`
2. `GH_TOKEN`
3. `GITHUB_TOKEN`
4. Token `gh` already stored, without requiring the user to think about `gh`:
   - `gh` config: `~/.config/gh/hosts.yml` (`oauth_token` / `users.*.oauth_token` for `github.com`)
   - optional fallback: `gh auth token` if `gh` is on PATH (convenience, not a hard dependency)

Never write tokens into `install-manifest.json` or logs.

Default API host: `https://api.github.com`. Enterprise can wait.

## In scope

Replace script uses of:

- `gh auth status` → token present + `GET /user` (or equivalent)
- `gh repo view` / default branch
- `gh api` contents, GraphQL PR templates, fork `parent`
- `gh pr list --state all --json …`
- `gh api` protected branches / pagination

Keep git for local refs, fetch, and merged-into-base. GitHub is metadata only.

## Out of scope

- `toolkit pr create` / `toolkit release publish` (Phase 5b, optional)
- Replacing `gh` in CI workflows that already use it
- GitHub App installation flow

## UX when there is no token

Match today’s honesty: say GitHub metadata was skipped (branch git-only mode) or fail where `pr_sum.sh` refuses to proceed. Do not tell the user to install `jq`.

Suggest:

```text
export GH_PAT=…   # or GH_TOKEN / GITHUB_TOKEN
# or: gh auth login   # toolkit reads the stored token
```

## Acceptance

Each row is a **`trial` case** in `github_test.go`.

- [ ] With only `GH_PAT` set and **no** `gh` binary, `toolkit pr` and `toolkit branch` load GitHub metadata (`httptest`).
- [ ] With `gh` logged in and no env token, the same commands work by reading a `hosts.yml` fixture (not a real login).
- [ ] Token precedence: env wins over `hosts.yml` (one trial row per source).
- [ ] `jq` is not referenced in helper code paths.
- [ ] Pagination limit documented (today: `gh pr list --limit 500`); warning when truncated.

## Status (as of 2026-12-02)

**Done (reports).** `gitreport/client.go` provides REST/GraphQL client and token resolver; reports use `*gitreport.Client` (no `gh` exec on report paths). Token fallback may still run `gh auth token` when the binary is on PATH. `install/attribution.go` unchanged.

## Test plan

Follow [`go-testing.mdc`](../../rules/go-testing.mdc):

- One `Test…` per exported symbol (`TestResolveToken`, `TestListPullRequests`, …).
- `httptest` fixtures generated from current `gh` script output.
- Token resolver cases as `trial` rows (env wins over file, missing everywhere).
- No network in `go test` by default.
