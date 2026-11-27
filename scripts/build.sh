#!/usr/bin/env bash
# Builds release binaries for all platforms into dist/. Must run on macOS:
# the macOS binaries use cgo for IOKit, everything else is pure Go. Each
# binary bundles the official cloudflared pinned in scripts/cloudflared.lock.
set -euo pipefail

version=${1:-dev}
for tool in go curl shasum tar gzip codesign; do
  command -v $tool >/dev/null || { echo "$tool not found on PATH" >&2; exit 1; }
done
[[ $(uname -s) == Darwin ]] || { echo "build.sh must run on macOS (cgo for IOKit)" >&2; exit 1; }

cd "$(dirname "$0")/.."
lock=scripts/cloudflared.lock
cloudflare_team=68WVV388M8 # Apple Developer Team ID that signs Cloudflare's macOS binaries
cf_version=$(awk '$1 == "version" {print $2}' "$lock")
[[ -n $cf_version ]] || { echo "no version in $lock" >&2; exit 1; }

# fetch_cloudflared ASSET: download once into .cache, verify against the lock.
fetch_cloudflared() {
  local asset=$1 file=.cache/cloudflared/$cf_version/$1
  local want; want=$(awk -v a="$asset" '$2 == a {print $1}' "$lock")
  [[ -n $want ]] || { echo "$asset is not pinned in $lock" >&2; exit 1; }
  if [[ ! -f $file ]]; then
    mkdir -p "$(dirname "$file")"
    curl -fsSL -o "$file.tmp" "https://github.com/cloudflare/cloudflared/releases/download/$cf_version/$asset"
    mv "$file.tmp" "$file"
  fi
  local got; got=$(shasum -a 256 "$file" | awk '{print $1}')
  [[ $got == "$want" ]] || { echo "$asset: SHA256 $got does not match pinned $want" >&2; rm -f "$file"; exit 1; }
  echo "$file"
}

# bundle_cloudflared OS ARCH: put that platform's cloudflared into bundle/.
bundle_cloudflared() {
  local os=$1 arch=$2 asset file
  case $os in
    darwin) asset=cloudflared-darwin-$arch.tgz ;;
    linux) asset=cloudflared-linux-$arch ;;
    windows) asset=cloudflared-windows-amd64.exe ;; # no arm64 build; runs emulated
  esac
  file=$(fetch_cloudflared "$asset")
  rm -rf bundle && mkdir bundle
  if [[ $os == darwin ]]; then
    tar -xzf "$file" -C bundle cloudflared
    codesign --verify --strict bundle/cloudflared
    [[ $(codesign -dv bundle/cloudflared 2>&1) == *$'\n'"TeamIdentifier=$cloudflare_team"$'\n'* ]] ||
      { echo "$asset is not signed by Cloudflare (team $cloudflare_team)" >&2; exit 1; }
    gzip -9 < bundle/cloudflared > bundle/cloudflared.gz && rm bundle/cloudflared
  else
    gzip -9 < "$file" > bundle/cloudflared.gz
  fi
  echo "$cf_version" > bundle/cloudflared.version
}

rm -rf dist && mkdir dist
ldflags="-s -w -X main.version=$version"

for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os=${target%/*} arch=${target#*/}
  out=dist/ptz-remote-$os-$arch
  [[ $os == windows ]] && out+=.exe
  bundle_cloudflared "$os" "$arch"
  if [[ $os == darwin ]]; then
    clang_arch=$([[ $arch == amd64 ]] && echo x86_64 || echo arm64)
    CGO_ENABLED=1 GOOS=$os GOARCH=$arch CC="clang -arch $clang_arch" go build -tags bundled -trimpath -ldflags "$ldflags" -o "$out" .
  else
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -tags bundled -trimpath -ldflags "$ldflags" -o "$out" .
  fi
  echo "built $out (cloudflared $cf_version)"
done
rm -rf bundle

# Apache-2.0 asks redistributors to pass the license on with the binaries.
curl -fsSL -o dist/cloudflared-LICENSE.txt "https://raw.githubusercontent.com/cloudflare/cloudflared/$cf_version/LICENSE"

(cd dist && shasum -a 256 ptz-remote-* > SHA256SUMS)
