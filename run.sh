#!/bin/sh
# One-liner launcher for macOS and Linux:
#   curl -fsSL https://github.com/schlomo/ptz-remote/releases/latest/download/run.sh | sh -s -- [options]
# Downloads the latest ptz-remote and the cloudflared it pins (once each),
# verifies both and runs ptz-remote with that cloudflared first on PATH.
# PTZ_REMOTE_RELEASE and PTZ_REMOTE_CLOUDFLARED_RELEASES point it elsewhere
# (the launcher test serves fake releases).
set -eu

repo=schlomo/ptz-remote
fail() { echo "$*" >&2; exit 1; }
for tool in curl awk; do command -v $tool >/dev/null || fail "$tool not found on PATH"; done
if command -v sha256sum >/dev/null; then sum() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null; then sum() { shasum -a 256 "$1" | cut -d' ' -f1; }
else fail "neither sha256sum nor shasum found on PATH"; fi

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case $(uname -m) in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) fail "unsupported CPU: $(uname -m)" ;;
esac
case $os in
  darwin) command -v tar >/dev/null || fail "tar not found on PATH"; cf_asset=cloudflared-darwin-$arch.tgz ;;
  linux) cf_asset=cloudflared-linux-$arch ;;
  *) fail "unsupported OS: $os" ;;
esac

release=${PTZ_REMOTE_RELEASE:-}
if [ -z "$release" ]; then
  # Resolve "latest" once, so all files come from one release.
  latest=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest")
  tag=${latest##*/}
  case $tag in v[0-9]*) ;; *) fail "could not find the latest release (got $latest)" ;; esac
  release=https://github.com/$repo/releases/download/$tag
fi
cf_releases=${PTZ_REMOTE_CLOUDFLARED_RELEASES:-https://github.com/cloudflare/cloudflared/releases/download}
cache=${XDG_CACHE_HOME:-$HOME/.cache}/ptz-remote
mkdir -p "$cache"

curl -fsSL "$release/SHA256SUMS" -o "$cache/SHA256SUMS"
curl -fsSL "$release/cloudflared.lock" -o "$cache/cloudflared.lock"

# fetch URL FILE SHA256: download unless FILE already has SHA256.
fetch() {
  [ -f "$2" ] && [ "$(sum "$2")" = "$3" ] && return
  echo "downloading ${2##*/} ..." >&2
  curl -fsSL "$1" -o "$2.tmp"
  [ "$(sum "$2.tmp")" = "$3" ] || { rm -f "$2.tmp"; fail "checksum mismatch for ${2##*/}"; }
  mv "$2.tmp" "$2"
}

asset=ptz-remote-$os-$arch
want=$(awk -v a="$asset" '$2 == a { print $1 }' "$cache/SHA256SUMS")
[ -n "$want" ] || fail "no $asset in $release"
fetch "$release/$asset" "$cache/$asset" "$want"
chmod +x "$cache/$asset"

cf_version=$(awk '$1 == "version" { print $2 }' "$cache/cloudflared.lock")
cf_want=$(awk -v a="$cf_asset" '$2 == a { print $1 }' "$cache/cloudflared.lock")
[ -n "$cf_version" ] && [ -n "$cf_want" ] || fail "no $cf_asset in $release/cloudflared.lock"
cf_dir=$cache/cloudflared-$cf_version
mkdir -p "$cf_dir"
fetch "$cf_releases/$cf_version/$cf_asset" "$cf_dir/$cf_asset" "$cf_want"
if [ ! -x "$cf_dir/cloudflared" ]; then
  if [ "$os" = darwin ]; then
    tar -xzOf "$cf_dir/$cf_asset" cloudflared > "$cf_dir/cloudflared.tmp"
  else
    cp "$cf_dir/$cf_asset" "$cf_dir/cloudflared.tmp"
  fi
  chmod +x "$cf_dir/cloudflared.tmp" && mv "$cf_dir/cloudflared.tmp" "$cf_dir/cloudflared"
fi

PATH=$cf_dir:$PATH exec "$cache/$asset" "$@"
