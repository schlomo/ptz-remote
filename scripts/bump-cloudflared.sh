#!/usr/bin/env bash
# Pins the latest cloudflared and, if that changed the lock, commits it to
# main and starts CI there, which releases it. Run by the monthly workflow;
# pushes made with GITHUB_TOKEN start no workflows, hence the explicit run.
set -euo pipefail
for tool in git gh; do
  command -v $tool >/dev/null || { echo "$tool not found on PATH" >&2; exit 1; }
done
[[ -n ${GH_TOKEN:-} ]] || { echo "GH_TOKEN is not set" >&2; exit 1; }
cd "$(dirname "$0")/.."

scripts/update-cloudflared.sh
if git diff --quiet -- scripts/cloudflared.lock; then
  echo "cloudflared is up to date"
  exit 0
fi
version=$(awk '$1 == "version" {print $2}' scripts/cloudflared.lock)
git -c user.name='github-actions[bot]' -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
  commit -m "Pin cloudflared $version" -- scripts/cloudflared.lock
git push origin HEAD:main
gh workflow run ci.yml --ref main
