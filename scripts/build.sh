#!/usr/bin/env bash
# Builds release binaries for all platforms into dist/. Must run on macOS:
# the macOS binaries use cgo for IOKit, everything else is pure Go.
set -euo pipefail

version=${1:-dev}
for tool in go shasum; do
  command -v $tool >/dev/null || { echo "$tool not found on PATH" >&2; exit 1; }
done
[[ $(uname -s) == Darwin ]] || { echo "build.sh must run on macOS (cgo for IOKit)" >&2; exit 1; }

cd "$(dirname "$0")/.."
rm -rf dist && mkdir dist
ldflags="-s -w -X main.version=$version"

for target in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64 windows/amd64 windows/arm64; do
  os=${target%/*} arch=${target#*/}
  out=dist/ptz-remote-$os-$arch
  [[ $os == windows ]] && out+=.exe
  if [[ $os == darwin ]]; then
    clang_arch=$([[ $arch == amd64 ]] && echo x86_64 || echo arm64)
    CGO_ENABLED=1 GOOS=$os GOARCH=$arch CC="clang -arch $clang_arch" go build -trimpath -ldflags "$ldflags" -o "$out" .
  else
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$ldflags" -o "$out" .
  fi
  echo "built $out"
done

(cd dist && shasum -a 256 ptz-remote-* > SHA256SUMS)
# The launchers fetch this pinned cloudflared next to ptz-remote.
cp scripts/cloudflared.lock dist/
