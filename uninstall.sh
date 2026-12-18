#!/usr/bin/env bash
#
# Thin wrapper: run toolkit uninstall.
#
#   uninstall.sh [--purge-project-rules]

set -euo pipefail

readonly BIN_TARGET="${HOME}/.cursor/ai-toolkit"

die() {
  echo "Error: $*" >&2
  exit 1
}

resolve_toolkit() {
  if command -v toolkit >/dev/null 2>&1; then
    command -v toolkit
    return 0
  fi
  if [[ -x "${BIN_TARGET}/toolkit" ]]; then
    printf '%s\n' "${BIN_TARGET}/toolkit"
    return 0
  fi
  die "toolkit not found on PATH or at ${BIN_TARGET}/toolkit"
}

exec "$(resolve_toolkit)" uninstall "$@"