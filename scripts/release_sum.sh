#!/usr/bin/env bash
#
# Deprecated shim — runs: toolkit release
#
# Usage: scripts/release_sum.sh [flags]
# Prefer: toolkit release [--pre-release <suffix>] [--no-fetch]

set -euo pipefail

echo "Deprecated: scripts/release_sum.sh — use 'toolkit release' instead (toolkit release -help)." >&2
exec toolkit release "$@"