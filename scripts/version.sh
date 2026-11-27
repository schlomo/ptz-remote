#!/usr/bin/env bash
# Prints the release version for HEAD: <major.minor from VERSION>.<patch>,
# where patch counts the commits since VERSION last changed. Editing VERSION
# starts a new line at .0; every other commit on main bumps the patch.
set -euo pipefail
cd "$(dirname "$0")/.."
command -v git >/dev/null || { echo "git not found on PATH" >&2; exit 1; }

base=$(tr -d '[:space:]' < VERSION)
[[ $base =~ ^[0-9]+\.[0-9]+$ ]] || { echo "VERSION must be MAJOR.MINOR, got '$base'" >&2; exit 1; }
[[ $(git rev-parse --is-shallow-repository) == false ]] || { echo "needs full git history (fetch-depth: 0)" >&2; exit 1; }

since=$(git log -1 --format=%H -- VERSION)
[[ -n $since ]] || { echo "VERSION is not committed yet" >&2; exit 1; }
echo "$base.$(git rev-list --count "$since..HEAD")"
