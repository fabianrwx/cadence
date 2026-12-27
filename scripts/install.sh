#!/bin/sh
# Cadence installer for macOS and Linux (including Windows WSL2).
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/fabianrwx/cadence/main/scripts/install.sh | sh
#
# Optional environment variables:
#   CADENCE_VERSION       Pin a specific release tag (e.g. v1.3.7). Defaults to latest.
#   CADENCE_INSTALL_DIR   Destination directory. Defaults to /usr/local/bin if writable, else ~/.local/bin.
#   CADENCE_REPO          GitHub repository (default: fabianrwx/cadence).
#   CADENCE_SKIP_CHECKSUM Set to 1 to skip SHA-256 verification (not recommended).

set -eu

REPO="${CADENCE_REPO:-fabianrwx/cadence}"
BIN_NAME="cadence"

say() {
  printf '%s\n' "$*"
}

err() {
  printf 'error: %s\n' "$*" >&2
  exit 1
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || err "required command not found: $1"
}

detect_os() {
  os="$(uname -s)"
  case "$os" in
    Linux)  printf 'linux' ;;
    Darwin) printf 'darwin' ;;
    MINGW*|MSYS*|CYGWIN*)
      err "native Windows shells are not supported. Run this installer inside WSL2, or run Cadence with Docker Desktop (docker compose up -d)."
      ;;
    *)
      err "unsupported operating system: $os"
      ;;
  esac
}

detect_arch() {
  arch="$(uname -m)"
  case "$arch" in
    x86_64|amd64)   printf 'amd64' ;;
    arm64|aarch64)  printf 'arm64' ;;
    *)
      err "unsupported CPU architecture: $arch"
      ;;
  esac
}

http_download() {
  url="$1"
  dest="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL --retry 3 --retry-delay 1 -o "$dest" "$url"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "$dest" "$url"
  else
    err "curl or wget is required to download Cadence"
  fi
}

resolve_latest_tag() {
  latest_url="https://github.com/${REPO}/releases/latest"
  if command -v curl >/dev/null 2>&1; then
    final_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$latest_url")" || err "failed to query latest release from $latest_url"
  elif command -v wget >/dev/null 2>&1; then
    final_url="$(wget --max-redirect=5 -qS --spider "$latest_url" 2>&1 | awk '/^[[:space:]]*Location:/ {url=$2} END {print url}' | tr -d '\r')" || err "failed to query latest release from $latest_url"
  else
    err "curl or wget is required to resolve the latest Cadence release"
  fi

  tag="${final_url##*/}"
  case "$tag" in
    v[0-9]*)
      printf '%s' "$tag"
      ;;
    *)
      err "could not determine latest release tag from $final_url (specify CADENCE_VERSION=vX.Y.Z if needed)"
      ;;
  esac
}

sha256_file() {
  file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$file" | awk '{print $NF}'
  else
    err "no SHA-256 tool found (install sha256sum, shasum, or openssl, or set CADENCE_SKIP_CHECKSUM=1)"
  fi
}

choose_install_dir() {
  if [ -n "${CADENCE_INSTALL_DIR:-}" ]; then
    printf '%s' "$CADENCE_INSTALL_DIR"
    return
  fi
  if [ -d "/usr/local/bin" ] && [ -w "/usr/local/bin" ]; then
    printf '/usr/local/bin'
  else
    printf '%s/.local/bin' "$HOME"
  fi
}

main() {
  need_cmd tar
  need_cmd awk
  need_cmd mktemp

  os="$(detect_os)"
  arch="$(detect_arch)"

  if [ -n "${CADENCE_VERSION:-}" ]; then
    raw_ver="${CADENCE_VERSION#v}"
    tag="v${raw_ver}"
    version="$raw_ver"
  else
    tag="$(resolve_latest_tag)"
    version="${tag#v}"
  fi

  archive="${BIN_NAME}_${version}_${os}_${arch}.tar.gz"
  base_url="https://github.com/${REPO}/releases/download/${tag}"
  archive_url="${base_url}/${archive}"
  checksums_url="${base_url}/checksums.txt"

  tmpdir="$(mktemp -d)"
  trap 'rm -rf "$tmpdir"' EXIT INT TERM

  say "Downloading Cadence ${tag} (${os}/${arch})..."
  http_download "$archive_url" "${tmpdir}/${archive}"

  if [ "${CADENCE_SKIP_CHECKSUM:-0}" != "1" ]; then
    say "Verifying SHA-256 checksum..."
    http_download "$checksums_url" "${tmpdir}/checksums.txt"
    expected="$(awk -v f="$archive" '$2 == f {print $1; exit}' "${tmpdir}/checksums.txt")"
    [ -n "$expected" ] || err "checksum entry for ${archive} not found in checksums.txt"
    actual="$(sha256_file "${tmpdir}/${archive}")"
    if [ "$expected" != "$actual" ]; then
      err "checksum mismatch for ${archive} (expected ${expected}, got ${actual})"
    fi
  fi

  tar -xzf "${tmpdir}/${archive}" -C "$tmpdir" "$BIN_NAME"
  [ -f "${tmpdir}/${BIN_NAME}" ] || err "archive did not contain expected binary: ${BIN_NAME}"

  install_dir="$(choose_install_dir)"
  mkdir -p "$install_dir"
  dest="${install_dir}/${BIN_NAME}"

  # Atomic replace via temp sibling inside install_dir
  tmp_dest="${install_dir}/.${BIN_NAME}.tmp.$$"
  cp "${tmpdir}/${BIN_NAME}" "$tmp_dest"
  chmod 0755 "$tmp_dest"
  mv -f "$tmp_dest" "$dest"

  say ""
  say "Installed $("${dest}" --version 2>/dev/null || printf 'cadence %s' "$tag") to ${dest}"

  case ":${PATH}:" in
    *":${install_dir}:"*) ;;
    *)
      say ""
      say "Note: ${install_dir} is not in your PATH. Add it with:"
      say "  export PATH=\"${install_dir}:\$PATH\""
      ;;
  esac

  say ""
  say "Start Cadence:"
  say "  cadence serve --addr 127.0.0.1:8080"
  say ""
  say "Or try it with a pre-seeded sample project:"
  say "  cadence serve --addr 127.0.0.1:8080 --seed"
}

main "$@"
