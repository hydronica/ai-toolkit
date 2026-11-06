# Auto-update after `git pull`: scripts symlink + repo git hooks

**Related:** the [`toolkit` CLI plan](toolkit-cli/README.md) turns `scripts/*.sh` helpers into `toolkit` subcommands. After that cutover, missing per-file script installs are less of a problem (one binary updates instead of new `*.sh` files). This document still applies to link-mode **asset** trees and any scripts that remain.

Planning document for making new toolkit scripts and commands reach installed users without manually re-running `install.sh` after every repo update. Focuses on **Option 3** (live `scripts/` symlink in link mode) and **Option 5** (git hooks in the ai-toolkit clone).

## Problem statement

Toolkit assets install globally under `~/.cursor/`:

| Asset | Install target | Link-mode behavior after `git pull` in clone |
|-------|----------------|-----------------------------------------------|
| `commands/`, `skills/`, `agents/` | `~/.cursor/{type}/ai-toolkit/` | **Whole tree symlinked** — new files (e.g. `commands/branch_cleanup.md`) appear immediately |
| `scripts/*.sh` | `~/.cursor/ai-toolkit/<name>` | **Per-file install** — new scripts (e.g. `branch_sum.sh`) do **not** appear until `install.sh` runs again |
| `rules/` | `~/.cursor/ai-toolkit/rules-source/` | Tree symlink/copy — updates on reinstall or link |
| Copy / curl install | Snapshot of release tarball | Nothing updates until user re-runs install |

`install.sh` already supports **smart updates**: it compares source commit to `~/.cursor/ai-toolkit/install-manifest.json` and reinstalls when the source moves. It also **repairs** missing per-script entries when install runs (`assets_need_repair` → `install_bin`). The gap is **users who pull but never run install** — especially confusing when a new **command** works (directory symlink) but the **script** path in docs does not (`~/.cursor/ai-toolkit/branch_sum.sh` missing).

## Goals

1. **Link-mode contributors** — after `git pull`, new and updated shell scripts under `scripts/` are usable without a separate install step (match commands/skills ergonomics).
2. **Clone workflow** — optional automation so `git pull` / merge in the ai-toolkit repo refreshes the global Cursor layout when needed.
3. **Preserve today’s contracts** — curl bootstrap, copy mode, preserved state (`projects.registry`, `install-manifest.json`, `.env`, binaries), and documented paths in skills/commands.
4. **No silent cross-repo magic** — hooks and symlinks only apply to people who clone ai-toolkit; curl-only users still re-run install (documented).

## Non-goals (initial release)

- Auto-updating copy-mode or online installs without user action (no background daemon).
- Replacing `install-manifest.json` or smart-update logic.
- Org-wide enforcement (CI on every laptop).
- Symlinking entire `~/.cursor/ai-toolkit` to the repo (state and binaries must stay local).

---

## Option 3: Symlink the live `scripts/` tree (link mode)

### Intent

In **link** mode, treat `scripts/` like `commands/`: one symlink from the install target to the repo’s `scripts/` directory so new files appear on pull. Keep **managed state and binaries** outside that tree (as today after legacy migration).

### Current behavior (baseline)

`install_bin()` in `install.sh`:

- Iterates `source_root/scripts/*`
- Symlinks or copies each entry to `~/.cursor/ai-toolkit/<basename>`
- Removes orphans not present in source
- Skips preserved names: `projects.registry`, `install-manifest.json`, `rules-source`, `.env`, and handles `cuse` / `db-query` via `ensure_binaries`

Commands use `install_resource()` → single symlink to `source_root/commands`.

### Proposed layout (link mode only)

```text
~/.cursor/ai-toolkit/
  install-manifest.json          # preserved (real file)
  projects.registry              # preserved
  .env                           # preserved (optional)
  rules-source/                  # symlink → <repo>/rules (unchanged)
  cuse, db-query                 # symlink → <repo>/scripts/{cuse,db-query} or built artifacts (unchanged)
  scripts/                       # NEW: symlink → <repo>/scripts  (entire directory)
```

**Script invocation paths** (choose one and document consistently):

| Style | Example | Notes |
|-------|---------|--------|
| **A. Nested (recommended)** | `bash "${HOME}/.cursor/ai-toolkit/scripts/branch_sum.sh"` | Clear separation of repo scripts vs local state; matches repo layout |
| **B. Flat compat** | Keep flat symlinks *and* `scripts/` symlink | Duplicative; repair logic harder; avoid unless migration period requires it |

Skills/commands today prefer flat paths (`~/.cursor/ai-toolkit/branch_sum.sh`). A migration should either:

- Update docs/skills/commands to nested `scripts/` paths, **or**
- Add thin wrapper symlinks at top level only for backward compatibility (maintenance cost).

**Recommendation:** adopt **nested paths** in docs and skills for new work; one-time install migration can add top-level symlinks for existing script names if we need zero doc churn (optional follow-up).

### Copy mode (unchanged)

Online and `--copy` installs continue to **copy** individual script files (or copy `scripts/` as a directory subtree under `BIN_TARGET/scripts/`). New files still require re-run install when commit/release changes — expected.

### Implementation notes

1. **`install_bin` link branch**
   - After `migrate_legacy_bin_target`, ensure `BIN_TARGET` is a real directory.
   - Remove per-file symlinks for managed shell scripts (not `cuse`/`db-query`).
   - Create `safe_symlink "${source_root}/scripts" "${BIN_TARGET}/scripts"`.
   - Do **not** place `projects.registry`, `install-manifest.json`, or `.env` inside repo `scripts/` (already enforced by migration).

2. **`assets_need_repair`**
   - Link mode: verify `link_target_matches "${BIN_TARGET}/scripts" "${source_root}/scripts"`.
   - Drop or narrow per-file script checks when `scripts/` symlink is the source of truth.
   - Keep checks for `cuse`/`db-query` and `rules-source`.

3. **`repair_assets` / orphan cleanup**
   - On repair, remove stale **flat** `*.sh` symlinks left from older installs when `scripts/` symlink is present (migration pass).

4. **Legacy installs**
   - Users on old flat layout: next `install.sh` run (commit change or `--force`) migrates to `scripts/` symlink.
   - `migrate_legacy_bin_target` already handles `~/.cursor/ai-toolkit` → repo `scripts/`; do not reintroduce whole-dir symlink at `BIN_TARGET` root.

5. **PATH hint**
   - Post-install message: add `~/.cursor/ai-toolkit/scripts` to PATH (or keep invoking via `bash …/scripts/foo.sh`).

6. **Tests**
   - Extend `scripts/test_install_layout.sh`: link install asserts `BIN_TARGET/scripts/branch_sum.sh` resolves to repo after adding a new file **without** second `install_bin` call (simulate pull by creating file in repo only).
   - Assert preserved files remain at `BIN_TARGET` root, not under `scripts/`.

### Risks and mitigations

| Risk | Mitigation |
|------|------------|
| User edits `~/.cursor/ai-toolkit/scripts/foo.sh` thinking it’s local | Document that link mode edits belong in the clone; copy mode is for isolation |
| Accidental commit of `projects.registry` into repo `scripts/` | Migration already moves registry out; `.gitignore` in repo should not include user registry |
| Broken symlink if clone moves | `assets_need_repair` on next install; document re-run `install.sh` from new clone path |
| `install-rules.sh` path | Stays at `BIN_TARGET/install-rules.sh` **or** `BIN_TARGET/scripts/install-rules.sh` — pick one; today flat `install-rules.sh` at bin root is assumed by `sync_registered_projects` |

**Open decision:** keep `install-rules.sh` at `${BIN_TARGET}/install-rules.sh` (copy/symlink single file at root for stable path) while other scripts live under `scripts/`. That matches `sync_registered_projects` without code changes.

### Acceptance criteria (Option 3)

- [ ] Link install from local clone: `BIN_TARGET/scripts` is a symlink to `<repo>/scripts`.
- [ ] Adding `scripts/new_tool.sh` in repo and pulling (no install): `bash ~/.cursor/ai-toolkit/scripts/new_tool.sh` works.
- [ ] `cuse` / `db-query` still update via `make` + symlink at `BIN_TARGET/` (or documented location).
- [ ] Copy/curl install behavior unchanged; manifest + smart update still correct.
- [ ] README documents link vs copy script paths and upgrade expectations.

---

## Option 5: Git hooks in the ai-toolkit repository

### Intent

For developers who **clone** ai-toolkit, run `install.sh` after pull/merge/checkout when the installed toolkit is behind the clone — so global assets and manifest catch up without remembering a manual step.

### Scope

- Hooks live **in this repo** (e.g. `.githooks/` + `core.hooksPath` or documented `cp` into `.git/hooks`).
- Only runs when git operations happen **inside the ai-toolkit clone** — not when users pull other projects.
- Complements Option 3: hooks matter most for **manifest**, **copy-mode reinstall**, **rules sync**, and **binary** updates; Option 3 reduces hook urgency for “new script file” in link mode.

### Suggested hooks

| Hook | When | Action |
|------|------|--------|
| `post-merge` | After `git pull` (merge) | Run installer if needed |
| `post-checkout` | Branch switch with file changes | Optional; lighter check only (debate — can be noisy) |

**Prefer `post-merge` only** for v1 to avoid running install on every branch checkout.

### Hook behavior (pseudologic)

```bash
#!/usr/bin/env bash
set -euo pipefail
ROOT="$(git rev-parse --show-toplevel)"
case "$(basename "$(realpath "${ROOT}")")" in
  ai-toolkit|AI-toolkit) ;;
  *) exit 0 ;;
esac
# Optional: skip if AI_TOOLKIT_SKIP_AUTO_INSTALL=1
exec "${ROOT}/install.sh" --check
# If plan would change assets/binaries/manifest, run:
# exec "${ROOT}/install.sh" [--sync-rules per policy]
```

Refinements:

1. **`install.sh --check` first** — if output is “up to date” and Option 3 link layout satisfied, exit 0 (fast).
2. **Non-interactive** — install must not prompt; today’s install is non-interactive ✓.
3. **Rule sync policy** — either always sync on auto-install (`default when assets change`) or require `AI_TOOLKIT_AUTO_SYNC_RULES=1` to avoid surprising project rule updates.
4. **Failure** — print clear message; do not block merge (`post-merge` failing can confuse users). Prefer: run install, on failure warn and exit 0, or exit 0 with stderr warning.

### Enabling hooks for contributors

**Option A — `core.hooksPath` (recommended)**

```bash
git config core.hooksPath .githooks
```

Commit `.githooks/post-merge` (executable). Document in `CONTRIBUTING.md` and README “Developer setup”.

**Option B — one-time setup script**

`scripts/setup-git-hooks.sh` that sets `core.hooksPath` or copies hooks into `.git/hooks` (worse for updates).

**Option C — optional only**

Do not set hooks by default; document manual enable. Lower surprise, less auto-update benefit.

**Recommendation:** Option A with **opt-in** documented in CONTRIBUTING (`git config core.hooksPath .githooks` after clone). Consider printing a one-line hint at end of `install.sh` when `source_kind=local`.

### Interaction with Option 3

| Scenario | Hook needed? |
|----------|----------------|
| Link mode, new `*.sh` only | **No** (after Option 3) |
| Link mode, new command/skill | **No** (already live) |
| Link mode, manifest/commit behind, rules sync | **Yes** — hook runs `install.sh` |
| Copy mode local install | **Yes** — full asset refresh |
| Binary release bump | **Yes** — `ensure_binaries` |

### Acceptance criteria (Option 5)

- [ ] `.githooks/post-merge` (or equivalent) committed; documented opt-in setup.
- [ ] Hook runs `install.sh` from repo root only when install plan is not fully “skip” (or always run install with smart skip — cheap when up to date).
- [ ] Failed install does not leave repo in a bad git state (merge already completed).
- [ ] `AI_TOOLKIT_SKIP_AUTO_INSTALL=1` documented for emergencies.
- [ ] CONTRIBUTING.md section: clone → install → enable hooks.

---

## Combined rollout plan

1. **Phase 1 — Option 3** — `install_bin` link layout + tests + README/skills path updates (nested `scripts/`).
2. **Phase 2 — Option 5** — `.githooks/post-merge` + contributor docs; optional `install.sh` hint.
3. **Phase 3 — Docs** — README “Upgrading”: curl users re-run one-liner; clone users pull (+ hooks); clarify link vs copy.

## Related work

- `issues/issues_mage.md` — future installer refactor must preserve bootstrap and `~/.cursor/` layout contracts.
- `README.md` — smart updates, `--check`, `--sync-rules`.
- `scripts/test_install_layout.sh` — legacy migration tests; extend for `scripts/` symlink.

## Open questions

1. **Flat vs nested script paths** in skills/commands — breaking change vs compat symlinks?
2. **Auto rule sync on hook** — default on or env-gated?
3. **`post-checkout`** — include for `git pull` via rebase (`pull.rebase`) — may need `post-rewrite` instead; document merge vs rebase pull.
4. **Ship hooks enabled by default** via `install.sh` setting `core.hooksPath` — convenient but modifies user git config (likely avoid without explicit flag).
