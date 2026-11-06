# Phase 5 — GitHub API inside `toolkit`

Reports talk to GitHub over HTTP. Users do not need `gh` or `jq` for `toolkit pr`, `toolkit release`, or `toolkit branch`.

Mutating flows (`gh pr create`, `gh release create`) stay in command markdown until a later optional phase.

## Goal

One token resolver + a small GitHub client used by the helper subcommands. Auth failures print how to set a token or run `gh auth login` (so existing `gh` users keep working without installing `gh` *for toolkit*).

## Token resolution (in order)

1. `GH_PAT`
2. `GH_TOKEN`
3. `GITHUB_TOKEN`
4. Token `gh` already stored, without requiring the user to think about `gh`:
   - `GH_ENTERPRISE_TOKEN` if you add GHE later (not required in v1)
   - `gh` config: typically `~/.config/gh/hosts.yml` (`oauth_token` / `users.*.oauth_token` for `github.com`)
   - optional fallback: `gh auth token` if `gh` is on PATH (convenience, not a hard dependency)

Never write tokens into `install-manifest.json`, `projects.json`, or logs.

Default API host: `https://api.github.com`. Enterprise can wait.

## In scope

Replace script uses of:

- `gh auth status` → token present + `GET /user` (or equivalent)
- `gh repo view` / default branch
- `gh api` contents, GraphQL PR templates, fork `parent`
- `gh pr list --state all --json …`
- `gh api` protected branches / pagination

Keep git for local refs, fetch, and merged-into-base. GitHub is metadata only.

Shared package e.g. `cmd/toolkit/internal/github` (or `internal/ghapi`).

## Out of scope

- `toolkit pr create` / `toolkit release publish` (can be a Phase 5b)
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

- [ ] With only `GH_PAT` set and **no** `gh` binary, `toolkit pr` and `toolkit branch` still load GitHub metadata in tests (httptest).
- [ ] With `gh` logged in and no env token, the same commands work by reading `hosts.yml` (test with a fixture file, not a real login).
- [ ] `jq` is not referenced in helper code paths.
- [ ] Pagination limits documented (today: `gh pr list --limit 500`; keep a warning when truncated).

## Test plan

- httptest servers for REST/GraphQL fixtures from current script output.
- Token resolver unit tests (env wins over file).
- No network in `go test` by default.
