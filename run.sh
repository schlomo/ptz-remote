#!/bin/sh
# One-liner launcher for macOS and Linux:
#   curl -fsSL https://github.com/schlomo/ptz-remote/releases/latest/download/run.sh | sh -s -- [options]
# Downloads the latest release binary for this machine (once) and runs it.
set -eu

repo=schlomo/ptz-remote
fail() { echo "$*" >&2; exit 1; }
command -v curl >/dev/null || fail "curl not found on PATH"
if command -v sha256sum >/dev/null; then sum() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null; then sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
else fail "neither sha256sum nor shasum found on PATH"; fi

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case $os in darwin | linux) ;; *) fail "unsupported OS: $os" ;; esac
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "unsupported CPU: $(uname -m)" ;;
esac

# Resolve "latest" once, so the checksums and the binary come from one release.
latest=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest")
tag=${latest##*/}
case $tag in v[0-9]*) ;; *) fail "could not find the latest release (got $latest)" ;; esac

asset=ptz-remote-$os-$arch
base=https://github.com/$repo/releases/download/$tag
cache=${XDG_CACHE_HOME:-$HOME/.cache}/ptz-remote
mkdir -p "$cache"

curl -fsSL "$base/SHA256SUMS" -o "$cache/SHA256SUMS"
want=$(awk -v a="$asset" '$2 == a { print $1 }' "$cache/SHA256SUMS")
[ -n "$want" ] || fail "no $asset in release $tag"

bin=$cache/$asset
if [ ! -x "$bin" ] || [ "$(sum "$bin")" != "$want" ]; then
  echo "downloading $asset $tag ..." >&2
  curl -fsSL "$base/$asset" -o "$bin.tmp"
  [ "$(sum "$bin.tmp")" = "$want" ] || fail "checksum mismatch for $asset"
  chmod +x "$bin.tmp" && mv "$bin.tmp" "$bin"
fi
exec "$bin" "$@"
