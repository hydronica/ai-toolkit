#!/usr/bin/env bash
#
# One-shot: combine install-manifest.json + projects.registry into catalog.json.
#
# Does not modify the source files. Safe to re-run (overwrites catalog.json).
# Requires jq. Used while Go toolkit reads catalog.json and bash still uses
# the original two files on the same machine / branch dual-run.
#
# Usage:
#   scripts/migrate-to-catalog.sh [toolkit-dir]
#
# Default toolkit-dir: ~/.cursor/ai-toolkit

set -euo pipefail

TOOLKIT_DIR="${1:-${HOME}/.cursor/ai-toolkit}"
MANIFEST="${TOOLKIT_DIR}/install-manifest.json"
REGISTRY="${TOOLKIT_DIR}/projects.registry"
CATALOG="${TOOLKIT_DIR}/catalog.json"

if ! command -v jq >/dev/null 2>&1; then
  echo "migrate-to-catalog: jq is required" >&2
  echo "  Install jq: https://jqlang.org/download/" >&2
  exit 1
fi

if [[ ! -d "${TOOLKIT_DIR}" ]]; then
  echo "migrate-to-catalog: directory not found: ${TOOLKIT_DIR}" >&2
  exit 1
fi

# Build projects JSON from pipe-delimited registry (same skip rules as former Go import).
projects_json='[]'
if [[ -f "${REGISTRY}" ]]; then
  projects_json="$(
    awk '
      /^[[:space:]]*$/ { next }
      /^[[:space:]]*#/ { next }
      {
        n = split($0, a, "|")
        if (n != 3) next
        path = a[1]; filter = a[2]; mode = a[3]
        if (path == "" || filter == "" || mode == "") next
        if (mode != "link" && mode != "copy") next
        printf "%s\t%s\t%s\n", path, filter, mode
      }
    ' "${REGISTRY}" | jq -R -s -c '
      split("\n")
      | map(select(length > 0))
      | map(split("\t"))
      | map(select(length == 3))
      | map({path: .[0], filter: .[1], mode: .[2]})
    '
  )"
fi

tmpdir="$(mktemp -d "${TMPDIR:-/tmp}/migrate-catalog.XXXXXX")"
trap 'rm -rf "${tmpdir}"' EXIT
out="${tmpdir}/catalog.json"

if [[ -f "${MANIFEST}" ]]; then
  if ! jq --argjson projects "${projects_json}" '
    if type != "object" then
      error("install-manifest.json root must be an object")
    else
      . + {projects: $projects}
    end
  ' "${MANIFEST}" > "${out}"; then
    echo "migrate-to-catalog: failed to merge ${MANIFEST}" >&2
    exit 1
  fi
else
  jq -n --argjson projects "${projects_json}" '{projects: $projects}' > "${out}"
fi

# Stable two-space indent (matches Go SaveState).
jq '.' "${out}" > "${CATALOG}"

echo "Wrote ${CATALOG}"
echo "  sources: ${MANIFEST} (unchanged), ${REGISTRY} (unchanged)"
