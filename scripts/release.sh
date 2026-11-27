#!/usr/bin/env bash
# Builds and publishes the GitHub release for HEAD. Idempotent: re-running
# for a commit that already has its release does nothing.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v gh >/dev/null || { echo "gh not found on PATH" >&2; exit 1; }
[[ -n ${GH_TOKEN:-} ]] || { echo "GH_TOKEN is not set" >&2; exit 1; }

tag=v$(scripts/version.sh)
head=$(git rev-parse HEAD)
if gh release view "$tag" >/dev/null 2>&1; then
  tagged=$(git ls-remote origin "refs/tags/$tag^{}" "refs/tags/$tag" | head -1 | cut -f1)
  draft=$(gh release view "$tag" --json isDraft -q .isDraft)
  [[ $tagged == "$head" && $draft == false ]] ||
    { echo "release $tag exists but is a draft or not for $head; fix it by hand" >&2; exit 1; }
  echo "$tag already released"
  exit 0
fi
scripts/build.sh "$tag"
gh release create "$tag" --target "$head" --title "$tag" --generate-notes \
  dist/* run.sh run.ps1
