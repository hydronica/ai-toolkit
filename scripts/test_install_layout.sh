#!/usr/bin/env bash
# Smoke tests for Phase 6 cutover: report shims forward to toolkit.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
failures=0

assert_ok() {
  local name="$1"
  shift
  if "$@"; then
    return 0
  fi
  echo "FAIL ${name}" >&2
  failures=$((failures + 1))
}

assert_contains() {
  local name="$1" haystack="$2" needle="$3"
  if [[ "${haystack}" == *"${needle}"* ]]; then
    return 0
  fi
  echo "FAIL ${name}: output missing '${needle}'" >&2
  failures=$((failures + 1))
}

if ! command -v toolkit >/dev/null 2>&1; then
  if [[ -x "${ROOT}/scripts/toolkit" ]]; then
    export PATH="${ROOT}/scripts:${PATH}"
  else
    echo "SKIP: toolkit not on PATH and ${ROOT}/scripts/toolkit missing (run make toolkit)" >&2
    exit 0
  fi
fi

err_pr="$(scripts/pr_sum.sh -help 2>&1 >/dev/null || true)"
assert_contains "pr_sum shim deprecation" "${err_pr}" "Deprecated"
assert_contains "pr_sum shim mentions toolkit pr" "${err_pr}" "toolkit pr"
assert_ok "pr_sum forwards to toolkit" scripts/pr_sum.sh -help

err_review="$(scripts/review_sum.sh -help 2>&1 >/dev/null || true)"
assert_contains "review_sum shim deprecation" "${err_review}" "Deprecated"
assert_ok "review_sum forwards to toolkit" scripts/review_sum.sh -help

if [[ "${failures}" -ne 0 ]]; then
  echo "${failures} test(s) failed" >&2
  exit 1
fi

echo "ok"