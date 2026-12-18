Install ai-toolkit Cursor rules into the **open project** at `.cursor/rules/ai-toolkit/`, filtered by detected language stacks and org rules from `DefaultManifest()` in the toolkit. Registers the project in `~/.cursor/ai-toolkit/catalog.json` for automatic sync on future `toolkit update` runs.

## Steps

1. **Confirm the target project** is the workspace you intend (Git root of the open folder). Pass the directory as the final argument when it is not the cwd: `toolkit rules install <path>`.

2. **Run rules install** from the project (or with a path argument):
   - Prefer: `toolkit rules install` (auto-detects stacks from `go.mod`, `bruno.json`, and similar markers)
   - If `toolkit` is missing, instruct the user to run `install.sh` or `go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest` then `toolkit update --yes`.
   - Use `toolkit rules install --dry-run` when the user wants to preview what would be installed.
   - Link vs copy comes from the global `"mode"` in `catalog.json` (empty mode links when the rules source is local).

3. **Registry and multi-project commands** (when the user asks to manage or sync across projects):
   - **List:** `toolkit rules list`
   - **Sync all registered:** `toolkit rules sync` (also runs automatically after `toolkit update` when assets change)
   - **Unregister:** `toolkit rules unregister <project-dir>` (rules on disk unchanged)
   - **Purge one project:** `toolkit rules purge <project-dir>`
   - **Purge all registered:** `toolkit rules purge --purge-all` (or `toolkit uninstall --purge-project-rules` before global uninstall)

4. **Interpret the output**
   - **Auto detection:** installs org rules plus stacks detected in the project. If no stack is detected and there are no org rules, the command errors — tell the user and discuss installing a specific stack via contributing docs (update `DefaultManifest()` for new stacks).
   - Report the installed file list and target path `.cursor/rules/ai-toolkit/`.
   - Remind the user to reload the workspace in Cursor and check **Customize → Rules**.

5. **Do not** install rules to `~/.cursor/rules/` — user-level rule files are not supported by Cursor. Project rules only.

## Registry

Stack and org membership is defined in `DefaultManifest()` in the ai-toolkit repository (`cmd/toolkit/internal/catalog/catalog.go`). Registered projects are stored in `~/.cursor/ai-toolkit/catalog.json` under `projects`.

When adding new language rules to the toolkit, update `DefaultManifest()`; do not hard-code file lists in this command.