#!/bin/sh
# Installs wr, the command line of Roomve Workspace, from the latest GitHub release.
#   curl -fsSL https://raw.githubusercontent.com/roomve-lab/roomve-workspace-cli/main/install.sh | sh
# Options (environment): WR_VERSION=0.1.0 for a given version, WR_INSTALL_DIR=/path for the folder.
set -eu

REPO="roomve-lab/roomve-workspace-cli"

fail() { echo "wr install: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || fail "needs $1"; }
need uname
if command -v curl >/dev/null 2>&1; then
  fetch() { curl -fsSL "$1" -o "$2"; }
  fetch_stdout() { curl -fsSL "$1"; }
elif command -v wget >/dev/null 2>&1; then
  fetch() { wget -qO "$2" "$1"; }
  fetch_stdout() { wget -qO- "$1"; }
else
  fail "needs curl or wget"
fi

case "$(uname -s)" in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail "unsupported system $(uname -s): on Windows use install.ps1, or download wr from https://github.com/$REPO/releases" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) fail "unsupported processor $(uname -m)" ;;
esac

version="${WR_VERSION:-}"
if [ -z "$version" ]; then
  version=$(fetch_stdout "https://api.github.com/repos/$REPO/releases/latest" |
    sed -n 's/.*"tag_name": *"v\{0,1\}\([^"]*\)".*/\1/p' | head -n 1)
  [ -n "$version" ] || fail "cannot find the latest release of $REPO"
fi
version="${version#v}"

archive="wr_${version}_${os}_${arch}.tar.gz"
base="https://github.com/$REPO/releases/download/v$version"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

echo "Downloading wr $version ($os/$arch)…"
fetch "$base/$archive" "$tmp/$archive"
fetch "$base/checksums.txt" "$tmp/checksums.txt"
expected=$(grep " $archive\$" "$tmp/checksums.txt" | cut -d ' ' -f 1)
[ -n "$expected" ] || fail "no checksum for $archive"
if command -v sha256sum >/dev/null 2>&1; then
  actual=$(sha256sum "$tmp/$archive" | cut -d ' ' -f 1)
else
  actual=$(shasum -a 256 "$tmp/$archive" | cut -d ' ' -f 1)
fi
[ "$expected" = "$actual" ] || fail "checksum mismatch for $archive"
tar -xzf "$tmp/$archive" -C "$tmp" wr

dir="${WR_INSTALL_DIR:-}"
if [ -z "$dir" ]; then
  if [ -w /usr/local/bin ]; then dir=/usr/local/bin; else dir="$HOME/.local/bin"; fi
fi
mkdir -p "$dir"
install -m 0755 "$tmp/wr" "$dir/wr" 2>/dev/null || { cp "$tmp/wr" "$dir/wr" && chmod 0755 "$dir/wr"; }

echo "✓ wr $version installed in $dir/wr"
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "  $dir is not in your PATH: add  export PATH=\"$dir:\$PATH\"  to your shell profile" ;;
esac
echo "Next: wr login"
