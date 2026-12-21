#!/usr/bin/env bash
#
# Public curl entrypoint: download toolkit (if needed) and exec toolkit update --yes.
#
#   sh -c "$(curl -fsSL https://raw.githubusercontent.com/hydronica/ai-toolkit/main/install.sh)"
#
# Contributors with a clone: prefer `go -C cmd/toolkit run . update --yes` or
#   go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest
# then `toolkit update --yes` (installs or refreshes Cursor assets).

set -euo pipefail

readonly GITHUB_REPO="hydronica/ai-toolkit"
readonly GITHUB_API="https://api.github.com/repos/${GITHUB_REPO}/releases/latest"
readonly BIN_TARGET="${HOME}/.cursor/ai-toolkit"

usage() {
  cat <<'EOF'
Usage: install.sh [--check] [--check-attribution]

  --check               Print update plan (toolkit update --dry-run)
  --check-attribution   Print CLI/IDE attribution (toolkit attribution)
  -h, --help            Show this help

Install mode and assets are controlled by toolkit and ~/.cursor/ai-toolkit/catalog.json
(link vs copy). Project rules: toolkit rules install|sync|…

Alternative (requires Go):
  go install github.com/hydronica/ai-toolkit/cmd/toolkit@latest
  toolkit update --yes
EOF
}

die() {
  echo "Error: $*" >&2
  exit 1
}

detect_platform() {
  local os arch
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  case "${os}" in
    linux) os="linux" ;;
    darwin) os="darwin" ;;
    mingw*|msys*|cygwin*) os="windows" ;;
    *) die "unsupported OS: $(uname -s)" ;;
  esac
  arch="$(uname -m)"
  case "${arch}" in
    x86_64|amd64) arch="amd64" ;;
    arm64|aarch64) arch="arm64" ;;
    *) die "unsupported architecture: ${arch}" ;;
  esac
  printf '%s_%s' "${os}" "${arch}"
}

fetch_latest_tag() {
  local json tag
  json="$(curl -fsSL "${GITHUB_API}")" || die "failed to fetch release info"
  tag="$(printf '%s' "${json}" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -1)"
  [[ -n "${tag}" ]] || die "failed to parse latest release tag"
  printf '%s' "${tag}"
}

download_toolkit_binary() {
  local platform tag ver asset url dest tmp checksum_url sum expected
  platform="$(detect_platform)"
  tag="$(fetch_latest_tag)"
  ver="${tag#v}"
  asset="toolkit_${ver}_${platform}"
  if [[ "${platform}" == windows_* ]]; then
    asset="${asset}.exe"
  fi
  url="$(curl -fsSL "${GITHUB_API}" | sed -n "s/.*\"browser_download_url\": *\"\([^\"]*${asset}[^\"]*\)\".*/\1/p" | head -1)"
  [[ -n "${url}" ]] || die "no release asset ${asset} (publish toolkit via GoReleaser first)"
  mkdir -p "${BIN_TARGET}"
  dest="${BIN_TARGET}/toolkit"
  [[ "${platform}" != windows_* ]] || dest="${dest}.exe"
  tmp="$(mktemp "${TMPDIR:-/tmp}/toolkit-download.XXXXXX")"
  trap 'rm -f "${tmp}"' RETURN
  echo "Downloading toolkit ${tag} (${asset})..." >&2
  curl -fsSL "${url}" -o "${tmp}" || die "download failed"
  checksum_url="$(curl -fsSL "${GITHUB_API}" | sed -n 's/.*"browser_download_url": *"\([^"]*\/toolkit_checksums\.txt\)".*/\1/p' | head -1)"
  [[ -n "${checksum_url}" ]] || die "no toolkit_checksums.txt release asset (publish toolkit via GoReleaser first)"
  sum="$(curl -fsSL "${checksum_url}" | awk -v a="${asset}" '$2 == a {print $1}')"
  [[ -n "${sum}" ]] || die "no checksum entry for ${asset} in toolkit_checksums.txt"
  if command -v shasum >/dev/null 2>&1; then
    expected="$(shasum -a 256 "${tmp}" | awk '{print $1}')"
  elif command -v sha256sum >/dev/null 2>&1; then
    expected="$(sha256sum "${tmp}" | awk '{print $1}')"
  else
    die "no sha256 tool (shasum or sha256sum) to verify ${asset}"
  fi
  [[ "${sum}" == "${expected}" ]] || die "checksum mismatch for ${asset}"
  mv "${tmp}" "${dest}"
  chmod +x "${dest}"
  trap - RETURN
  printf '%s' "${dest}"
}

resolve_toolkit() {
  if command -v toolkit >/dev/null 2>&1; then
    command -v toolkit
    return 0
  fi
  local installed="${BIN_TARGET}/toolkit"
  if [[ -x "${installed}" ]]; then
    printf '%s' "${installed}"
    return 0
  fi
  if [[ -x "${BIN_TARGET}/toolkit.exe" ]]; then
    printf '%s' "${BIN_TARGET}/toolkit.exe"
    return 0
  fi
  if [[ -n "${BASH_SOURCE[0]:-}" ]]; then
    script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
    if [[ -x "${script_dir}/scripts/toolkit" ]]; then
      printf '%s' "${script_dir}/scripts/toolkit"
      return 0
    fi
  fi
  download_toolkit_binary
}

map_toolkit_args() {
  TOOLKIT_ARGS=(update --yes)
  while (($# > 0)); do
    case "$1" in
      -h|--help)
        usage
        exit 0
        ;;
      --check)
        TOOLKIT_ARGS=(update --dry-run)
        ;;
      --check-attribution)
        TOOLKIT_ARGS=(attribution)
        ;;
      --force|--link|--copy|--sync-rules|--no-sync-rules|--use-go)
        die "${1} is no longer supported — edit catalog.json \"mode\" or use toolkit rules"
        ;;
      *)
        die "unknown argument: ${1} (see install.sh --help)"
        ;;
    esac
    shift
  done
}

main() {
  map_toolkit_args "$@"
  toolkit_bin="$(resolve_toolkit)"
  exec "${toolkit_bin}" "${TOOLKIT_ARGS[@]}"
}

main "$@"