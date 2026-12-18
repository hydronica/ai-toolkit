Generate a pull request for the current Git branch. The PR body comes from the **PR template** section of `toolkit pr` (repo/org template or the built-in default).

## Steps

1. **Collect context** with `toolkit pr` (summarizes the current branch against the integration base, **resolves a GitHub token**, **verifies branch push status**, **detects PR templates**, and **prints the template body**). Run it from the **repository you are opening the PR for** (the project worktree, usually the workspace root):
   - Prefer: `toolkit pr` (installed by `install.sh` into `~/.cursor/ai-toolkit/` on `PATH`)
   - If `toolkit` is missing, instruct the user to run `install.sh` from the ai-toolkit repo.
   - **IMPORTANT:** When running via Shell tool, use `required_permissions: ["full_network"]` when the command needs network access for GitHub metadata.
   - Set `GH_PAT`, `GH_TOKEN`, or `GITHUB_TOKEN`, or run `gh auth login` so toolkit can read the stored token.

2. **Decide with the user before opening a PR**
   - If the summary indicates merge/rebase conflicts or that the branch is far behind the base, **stop and ask** how they want to proceed (rebase, merge, or abort).
   - Fill the template’s summary section from commit messages and changed paths; keep checklist items honest.
   - If changed files do not match the commit messages, say so and offer to base the summary on a full diff if they want.

3. **Create the PR** only when step 2 needs no further user decision (or the user explicitly said to continue despite unpushed commits or similar).
   - Ensure GitHub CLI works: if `gh auth status` is not successful, tell the user to run `gh auth login` instead of creating the PR.
   - **PR body:** copy the filled template from the `PR template` section of `toolkit pr` output into a temporary file, then run:
     `gh pr create --title "<concise title, at most five words>" --body-file <that-file>`
   - When `toolkit pr` reports a local template path, you may instead use `--template <path>` with that file after filling it in place.
   - Use `--draft` when the change set is incomplete or the user asked for a draft. Use `--base <branch>` when the target branch is not the repository default.
   - **IMPORTANT:** Use `required_permissions: ["full_network"]` when running `gh pr create` via Shell tool