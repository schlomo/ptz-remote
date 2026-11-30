#!/usr/bin/env bash
# Pins the cloudflared release that run.sh and run.ps1 fetch (published with
# each release as cloudflared.lock): writes its version and
# GitHub's SHA256 digest of each asset to scripts/cloudflared.lock. The sums
# in Cloudflare's release notes are not used: for the macOS archives they
# predate code signing and never match. Usage: scripts/update-cloudflared.sh [TAG]
set -euo pipefail

for tool in gh jq; do
  command -v $tool >/dev/null || { echo "$tool not found on PATH" >&2; exit 1; }
done
cd "$(dirname "$0")"
trap 'rm -f cloudflared.lock.tmp' EXIT

tag=${1:-$(gh release view --repo cloudflare/cloudflared --json tagName -q .tagName)}
release=$(gh api "repos/cloudflare/cloudflared/releases/tags/$tag")
assets=(cloudflared-darwin-amd64.tgz cloudflared-darwin-arm64.tgz cloudflared-linux-amd64 cloudflared-linux-arm64 cloudflared-windows-amd64.exe)

{
  echo "# cloudflared that run.sh and run.ps1 fetch; regenerate with scripts/update-cloudflared.sh"
  echo "version $tag"
  for asset in "${assets[@]}"; do
    sum=$(jq -r --arg a "$asset" '.assets[] | select(.name == $a) | .digest // empty' <<<"$release")
    [[ $sum =~ ^sha256:[0-9a-f]{64}$ ]] || { echo "no SHA256 digest for $asset in release $tag" >&2; exit 1; }
    sum=${sum#sha256:}
    echo "$sum  $asset"
  done
} > cloudflared.lock.tmp
mv cloudflared.lock.tmp cloudflared.lock
echo "pinned cloudflared $tag"
