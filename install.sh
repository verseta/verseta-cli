#!/bin/sh
# Installs the verseta CLI for macOS or Linux from the latest release.
#   curl -fsSL https://raw.githubusercontent.com/verseta/verseta-cli/main/install.sh | sh
# The checksum catches a broken or partial download; it comes from the same release as the binary.
# VERSETA_INSTALL_DIR chooses the directory (default ~/.local/bin); VERSETA_VERSION a release (default the latest).
set -eu

repo="verseta/verseta-cli"
dir="${VERSETA_INSTALL_DIR:-$HOME/.local/bin}"
version="${VERSETA_VERSION:-}"

fail() {
  echo "verseta: $1" >&2
  exit 1
}

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "this script installs on macOS and Linux. For Windows, download from https://github.com/$repo/releases" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "no build for $(uname -m)" ;;
esac
command -v curl >/dev/null 2>&1 || fail "curl is needed"
command -v tar >/dev/null 2>&1 || fail "tar is needed"

if [ -n "$version" ]; then
  case "$version" in v*) ;; *) version="v$version" ;; esac
  case "$version" in v[0-9]*) ;; *) fail "VERSETA_VERSION should look like v1.2.3" ;; esac
  case "$version" in *[!A-Za-z0-9._-]*) fail "VERSETA_VERSION should look like v1.2.3" ;; esac
  base="https://github.com/$repo/releases/download/$version"
else
  base="https://github.com/$repo/releases/latest/download"
fi
archive="verseta_${os}_${arch}.tar.gz"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' INT TERM

curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 -o "$tmp/$archive" "$base/$archive" || fail "could not download $base/$archive"
curl -fsSL --proto '=https' --proto-redir '=https' --tlsv1.2 -o "$tmp/checksums.txt" "$base/checksums.txt" || fail "could not download the checksums"

want="$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")"
[ -n "$want" ] || fail "the release has no checksum for $archive"
if command -v sha256sum >/dev/null 2>&1; then
  got="$(sha256sum "$tmp/$archive" | awk '{ print $1 }')"
elif command -v shasum >/dev/null 2>&1; then
  got="$(shasum -a 256 "$tmp/$archive" | awk '{ print $1 }')"
else
  fail "sha256sum or shasum is needed to check the download"
fi
[ "$got" = "$want" ] || fail "the download does not match its checksum; nothing was installed"

tar -xzf "$tmp/$archive" -C "$tmp" verseta
mkdir -p "$dir"
# Into the directory first, then renamed there: a move from another filesystem could leave half a binary in place.
cp "$tmp/verseta" "$dir/.verseta.$$"
chmod 755 "$dir/.verseta.$$"
mv -f "$dir/.verseta.$$" "$dir/verseta"

installed="$("$dir/verseta" version)" || fail "installed to $dir/verseta, but it does not run on this machine"
echo "Installed $installed to $dir/verseta"
case ":$PATH:" in
  *":$dir:"*) echo "Next: verseta login" ;;
  *) echo "$dir is not on your PATH. Add it, or run $dir/verseta login" ;;
esac
