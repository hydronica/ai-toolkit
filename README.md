# AI-Toolkit

Versioned, shareable AI assets for [Cursor](https://cursor.com) and Claude-based workflows. Use this repository to distribute rules, commands, skills, prompts, and scripts across teams and codebases with consistent quality.

## Repository layout (template)

Organize tools for consumption via the install/uninstall scripts (Cursor integration) and for copy/paste of prompts and skills where needed:

```text
  rules/                    # Cursor project rules (.md / .mdc)
  commands/                 # Reusable command definitions or snippets
  skills/                   # Agent skill descriptions (e.g. SKILL.md-style)
  agents/                   # Agent definitions consumed by Cursor
  docs/                     # Platform notes (e.g. Cursor setup and behavior)
```



## Installing the repo

Supported platforms:

- macOS
- Linux
- Windows with [Git Bash](https://git-scm.com/downloads)

Clone and run `install.sh`, or:

```
bash -c "$(curl -fsSL https://raw.githubusercontent.com/hydronica/ai-toolkit/main/install.sh)"
```

`[install.sh](install.sh)` installs toolkit assets **globally under your Cursor home layout**:

- `${HOME}/.cursor/commands/ai-toolkit`
- `${HOME}/.cursor/skills/ai-toolkit`
- `${HOME}/.cursor/agents/ai-toolkit`
- `${HOME}/.cursor/ai-toolkit` — `toolkit` CLI, `cuse`, `db-query`, canonical `rules-source/`, and `catalog.json`. Binaries use extensionless names on all platforms (release ZIPs on Windows are still `*.exe`; they install as `toolkit`, `cuse`, and `db-query`). Legacy `toolkit.exe` installs are removed on the next download. Add that directory to `PATH`; see the post-install hint from `toolkit update`.

`install.sh` downloads `toolkit` from GitHub releases (when needed) and runs `toolkit update --yes`. On Windows, the curl bootstrap mirrors the Go installer: it drops stale `toolkit.exe` and renames the previous `toolkit` to `toolkit.old` before replacing it. Install mode (link vs copy) and the install snapshot live in `~/.cursor/ai-toolkit/catalog.json`. Use `./install.sh --check` (or `toolkit update --dry-run`) for a plan without changes and `toolkit attribution` for CLI/IDE status.

**Auto-update:** `catalog.json` includes `"auto_update"` (default `true`). When enabled, most `toolkit` commands (after a six-hour cooldown) run the same check as `toolkit update` in a goroutine and wait for it to finish before exiting. Local clone installs skip updates while the repo has uncommitted changes or is not on the default branch; fix that in your clone and run `toolkit update`. Set `"auto_update": false` to disable, or `AI_TOOLKIT_NO_AUTO_UPDATE=1` for one process.

**Contributors (local clone):** `go -C cmd/toolkit run . update --yes` or `make toolkit && toolkit update --yes`. `make cuse`, `make db-query`, and `make toolkit` write binaries to `~/.cursor/ai-toolkit` by default (`AI_TOOLKIT_BIN=...` overrides; this is separate from Go’s `GOBIN` env var). Link mode is the default when `catalog.json` mode is empty and you install from a clone. Online installs use copy mode and download release binaries. Until 2027-07-01, install also writes deprecated `*_sum.sh` shims there that forward to `toolkit` subcommands.

Helpers: `toolkit review`, `toolkit pr`, `toolkit release`, `toolkit branch`, and `toolkit rules`. GitHub metadata uses a token (`GH_PAT`, `GH_TOKEN`, `GITHUB_TOKEN`, or `gh auth login`); `gh` is optional except for `gh pr create` / `gh release create` in command docs. Legacy `projects.registry` (and `install-manifest.json`) is migrated to `catalog.json` once, in Go, on the first `toolkit update` — no repo checkout or jq needed.

## Dependencies

What you need beyond a normal Cursor install. Optional pieces are called out in install output when they matter.

| Area | Required | Optional |
|------|----------|----------|
| **Core install** (`install.sh` → `toolkit update --yes`) | Shell, `curl` | [Go](https://go.dev/) for local builds |
| **Project rules** (`toolkit rules`) | `toolkit` on `PATH` | None |
| **Capture HTML** (`@capture-html`) | [Chrome DevTools MCP](#chrome-devtools-mcp) with `--workspace=${userHome}/Downloads`; host `base64` to decode the stitched PNG | Node.js + Chrome; absolute `npx` path when using nvm (see [setup](#chrome-devtools-mcp)) |
| **Draw.io diagrams** (`drawio.mdc`) | [Draw.io Integration](https://marketplace.visualstudio.com/items?itemName=hediet.vscode-drawio) (or Cursor equivalent) to edit committed `.drawio.svg` / `.drawio.png` | [draw.io MCP](#drawio-mcp) when the agent should draft or iterate diagrams in chat |
| **Branch cleanup / PR helpers** | Git, `toolkit` | GitHub token env or `gh auth login` for full GitHub metadata |

Skills and commands should keep new dependencies rare; see [CONTRIBUTING.md](CONTRIBUTING.md) (authoring skills). MCP-backed workflows are listed in **[MCP servers](#mcp-servers)**.

## MCP servers

Some skills and rules need [MCP](https://cursor.com/docs/mcp) tools. Add each server under **`mcpServers`** in `~/.cursor/mcp.json` or `.cursor/mcp.json`, merge multiple blocks into one file, then enable them in **Cursor Settings → MCP**. Use **`${userHome}`** in paths ([config interpolation](https://cursor.com/docs/mcp)) instead of hard-coded usernames.

| Toolkit asset | MCP |
|---------------|-----|
| `@capture-html` | [Chrome DevTools](#chrome-devtools-mcp) |
| `drawio.mdc` | [draw.io](#drawio-mcp) (optional) |
| `db-query` | [db-query](#db-query-mcp-optional) |

### Chrome DevTools MCP

**For:** [`@capture-html`](skills/capture-html/SKILL.md) — browser navigation, screenshots, in-page stitch. **Requires:** [Node.js](https://nodejs.org/) LTS, [Chrome](https://www.google.com/chrome/), and [chrome-devtools-mcp](https://github.com/ChromeDevTools/chrome-devtools-mcp).

1. Run `command -v npx` and note the path (nvm/fnm users need this — Cursor often does not load your shell `PATH`). 
2. Merge the block below into `mcp.json`. Set **`command`** and the Node segment in **`env.PATH`** to that `npx` path; align `v22.23.4` with your version under `${userHome}/.nvm/versions/node/`.
3. **`--workspace=${userHome}/Downloads`** — required so `take_screenshot` can write where the skill saves PNGs.
4. **Extensions (optional):** keep `--categoryExtensions`, `--ignore-default-chrome-arg=--disable-extensions`
   
```json
{
  "mcpServers": {
    "chrome-devtools": {
      "command": "${userHome}/.nvm/versions/node/v22.23.4/bin/npx",
      "args": [
        "-y",
        "chrome-devtools-mcp@latest",
        "--workspace=${userHome}/Downloads",
        "--categoryExtensions=true",
        "--ignore-default-chrome-arg=--disable-extensions"
      ],
      "env": {
        "PATH": "${userHome}/.nvm/versions/node/v22.23.4/bin:/usr/local/bin:/usr/bin:/bin"
      }
    }
  }
}
```

If MCP stays red but `npx -y chrome-devtools-mcp@latest --version` works in a terminal, fix **`command`** / **`env.PATH`**. Screenshot path errors mean missing **`--workspace`**. Restart MCP after changing extension flags. More: [configuration](https://github.com/ChromeDevTools/chrome-devtools-mcp/blob/main/docs/configuration.md).

### draw.io MCP

**For:** optional agent diagram drafts with [`drawio.mdc`](rules/drawio.mdc) (always installed with org rules via `toolkit rules install`). Committed files still use embedded XML in `.drawio.svg` / `.drawio.png`; use the [Draw.io Integration](https://marketplace.visualstudio.com/items?itemName=hediet.vscode-drawio) extension to edit them.

**Hosted (Cursor 2.6+, inline in chat)** — diagram data goes to `mcp.draw.io` ([privacy](https://www.drawio.com/docs/manual/generate/drawio-mcp-server/)):

```json
{
  "mcpServers": {
    "drawio": {
      "url": "https://mcp.draw.io/mcp"
    }
  }
}
```


### db-query MCP (optional)

**For:** read-only queries via [`cmd/db-query`](cmd/db-query/README.md) after `install.sh` (with Go) or `make db-query`. Place `config.toml` beside the binary (`config.example.toml`).

```json
{
  "mcpServers": {
    "db-query": {
      "command": "${userHome}/.cursor/ai-toolkit/db-query",
      "args": ["-mcp"]
    }
  }
}
```

### uninstall

`[uninstall.sh](uninstall.sh)` removes global toolkit paths. By default it does **not** remove project rules under `.cursor/rules/ai-toolkit/`. Use `uninstall.sh --purge-project-rules` to remove rules from all registered projects first.

```
sh -c "$(curl -fsSL https://raw.githubusercontent.com/hydronica/ai-toolkit/main/uninstall.sh)"
```



### Installing rules in a project

Rules must live in each project’s `.cursor/rules/` tree. The first install **registers** the project in `~/.cursor/ai-toolkit/catalog.json` so future `toolkit update` runs can sync it.

Use one of:

- **Command:** invoke `install_rules` in Agent chat (see `[commands/install_rules.md](commands/install_rules.md)`).
- **CLI:** `toolkit rules install` from the project directory (auto-detects stacks from `go.mod`, Bruno markers, and similar).
- **Sync all registered projects:** `toolkit rules sync`
- **List registered projects:** `toolkit rules list`
- **Cursor UI:** **Settings → Rules → Remote rule (GitHub)** syncs into `.cursor/rules/imported/<repoName>/` ([Importing rules](https://cursor.com/docs/rules#importing-rules)).

**Registry format** (`~/.cursor/ai-toolkit/catalog.json` → `projects` array): paths registered for sync; filter/mode fields in the file are ignored when loading (projects are reinstalled with auto-detect on sync).

See `[docs/cursor.md](docs/cursor.md)` for Cursor setup, rule discovery limits, and troubleshooting.

### Suggested user rules

After you install project rules, add this **user rule** so the agent reports which project rules actually guided its work. That makes it easy to see during prompts whether rules attached — if the table is empty or shows “none matched,” something may be misconfigured.

**How to add manually**

1. Open **Cursor → Settings → Rules → User Rules**.
2. Paste the block below (merge with any existing user rules).
3. Save. User rules sync to other machines on the same Cursor account (`[docs/cursor.md](docs/cursor.md)`).

**Suggested text**

```markdown
Rule Attribution:

End every response with **Rules applied** (last section).

Before planning code changes, read matching project rules per [`AGENTS.md`](AGENTS.md) and let the plan follow those conventions, not only issue docs.

List only rules that were in context (globs, alwaysApply, description match, `@` mention, or opened because `AGENTS.md` required them). Do not guess rule names.

## Rules applied

| File / Pattern | Rules |
|------|-------|
| `path/or/pattern` | `rule-name` |

Use `— | None` for read-only turns with no matching project rules; `— | No Rules` if none loaded. On plans, use planned paths or globs when you consulted rules for that scope. Otherwise one row per changed file or planned pattern; collapse paths with the same rule set; alphabetize rule names in each cell.
```



### Troubleshooting

- `Operation not permitted` **or symlink errors:** Run with `--copy`, or enable symlink support (e.g. Windows Developer Mode).
- **Missing directories / download errors:** The remote tarball must contain `commands`, `skills`, `agents`, and `rules`; a sparse upstream repo will fail validation until those folders exist.
- **`toolkit pr` / `toolkit branch` metadata skipped:** Set `GH_PAT`, `GH_TOKEN`, or `GITHUB_TOKEN`, or run `gh auth login` so toolkit can read the stored token.



## Using assets with Cursor

- **User-level install:** After `install.sh`, commands, skills, and agents live under `~/.cursor/{commands,skills,agents}/ai-toolkit`, with `toolkit`, `cuse`, `db-query`, `rules-source/`, and (until 2027-07-01) legacy `*_sum.sh` shims at `~/.cursor/ai-toolkit`.
- **Project rules:** Run `toolkit rules install` or the `install_rules` command to install filtered rules into `<project>/.cursor/rules/ai-toolkit/`. Projects are registered automatically for sync on the next `toolkit update` run.
- **Go rules:** `go-standards.mdc`, `go-testing.mdc`, and companion `go-project-structure.md` — installed when Go is detected or `--filter go` is used.
- **Bruno rules:** `bruno.mdc` — installed when a Bruno collection is detected (`bruno/`, `bruno.json`, or `collection.bru`) or `--filter bruno` is used.
- **Draw.io:** `drawio.mdc` — always installed with org rules (so first diagrams are covered); attaches via `**/*.drawio*` globs. Optional **[draw.io MCP](#drawio-mcp)** for agent-authored diagrams; use the Draw.io VS Code extension for edits on committed files.
- **Skills:** `skills/red-green-bug-fix/` — replication contract, RED/GREEN bug fix; invoke `@red-green-bug-fix` (not auto-attached). `skills/branch-cleanup/` — remote/local branch audit via `toolkit branch`; invoke `@branch-cleanup` or `/ai-toolkit/branch_cleanup` (deletes only after confirmation).
- **PR ready:** `commands/pr_ready.md` + `skills/pr-ready/` — check changes against `CONTRIBUTING.md`, `AGENTS.md`, and project rules before opening a PR; invoke `/ai-toolkit/pr_ready` or `@pr-ready`. For best results, install project rules with `install_rules` first.
- **Capture HTML:** `skills/capture-html/` — capture a whole web page as one PNG via the Chrome DevTools MCP; stitches viewport sections in the browser when lazy panels (for example Grafana) would be blank in a full-page capture. Invoke `@capture-html`. See **[MCP servers → Chrome DevTools](#chrome-devtools-mcp)** and **Dependencies**.
- **AGENTS.md:** For simpler, repo-wide instructions without per-rule metadata, use `AGENTS.md` in the project root (or nested directories). See [AGENTS.md](https://cursor.com/docs/rules#agentsmd).
- **Precedence:** If you use Team Rules, remember order is **Team → Project → User** when guidance conflicts. See [Team Rules](https://cursor.com/docs/rules#team-rules).

