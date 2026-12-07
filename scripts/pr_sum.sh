#!/usr/bin/env bash
#
# Deprecated shim — runs: toolkit pr
#
# Usage: scripts/pr_sum.sh [flags]
# Prefer: toolkit pr [--base <ref>] [--no-fetch]

set -euo pipefail

echo "Deprecated: scripts/pr_sum.sh — use 'toolkit pr' instead (toolkit pr -help)." >&2
exec toolkit pr "$@"