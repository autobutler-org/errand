#!/usr/bin/env bash
# Fails when the runner in the newest chart release has been out of date for too long.
# The clock starts at the first runner release after ours, as GitHub's 63-day limit does.
set -euo pipefail
MAX_DAYS=${MAX_DAYS:-30}
repo=autobutler-org/errand
for tool in gh jq; do
  command -v "$tool" >/dev/null || { echo "missing $tool: install it, then try again" >&2; exit 1; }
done

chart=$(gh api "repos/$repo/releases/latest" --jq .tag_name)
shipped=$(gh api -H 'Accept: application/vnd.github.raw' "repos/$repo/contents/charts/errand/values.yaml?ref=$chart" |
  sed -nE 's|^ *image: ghcr.io/actions/actions-runner:([0-9.]+).*|\1|p' | head -1)
[[ -n $shipped ]] || { echo "no runner version found in $repo $chart" >&2; exit 1; }

gh api 'repos/actions/runner/releases?per_page=100' | jq -r --arg v "v$shipped" --arg chart "$chart" --argjson max "$MAX_DAYS" '
  map(select((.prerelease or .draft) | not))
  | (map(select(.tag_name == $v))[0].published_at // error("runner \($v) is not among the last 100 releases")) as $ours
  | map(select(.published_at > $ours)) | sort_by(.published_at)
  | if length == 0 then "ok: errand \($chart) ships \($v), the newest runner"
    else ((now - (.[0].published_at | fromdate)) / 86400 | floor) as $days
    | "errand \($chart) ships runner \($v), out of date for \($days) days (limit \($max)). Newest is \(.[-1].tag_name)."
    + (if $days > $max then " Merge the Renovate update to publish a new chart.\n" | halt_error(1) else "" end)
    end'
