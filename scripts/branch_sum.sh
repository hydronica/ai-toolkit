#!/usr/bin/env bash
#
# Deprecated shim — runs: toolkit branch
#
# Usage: scripts/branch_sum.sh [flags]
# Prefer: toolkit branch (toolkit branch -help for audit flags and --json)

set -euo pipefail

echo "Deprecated: scripts/branch_sum.sh — use 'toolkit branch' instead (toolkit branch -help)." >&2
exec toolkit branch "$@"