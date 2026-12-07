#!/usr/bin/env bash
#
# Deprecated shim — runs: toolkit review
#
# Usage: scripts/review_sum.sh [flags]
# Prefer: toolkit review [--base <ref>] [--scope branch|uncommitted] [--no-fetch]

set -euo pipefail

echo "Deprecated: scripts/review_sum.sh — use 'toolkit review' instead (toolkit review -help)." >&2
exec toolkit review "$@"