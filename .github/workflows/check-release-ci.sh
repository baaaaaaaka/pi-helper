#!/usr/bin/env bash
set -euo pipefail

tag=${GITHUB_REF_NAME:?Expected a release tag}
repo=${GITHUB_REPOSITORY:?Expected the release repository}
commit=$(git rev-parse --verify "refs/tags/$tag^{commit}")
if [[ "$commit" != "$(git rev-parse HEAD)" ]]; then
  echo "Release tag $tag points to $commit, but the checkout is at a different commit." >&2
  exit 1
fi

for event in push workflow_dispatch; do
  run=$(gh api --method GET "repos/$repo/actions/workflows/ci.yml/runs" \
    -f "head_sha=$commit" -f "event=$event" -f status=success -F per_page=1 \
    --jq '.workflow_runs[] | select(.status == "completed" and .conclusion == "success") | .html_url')
  if [[ -n "$run" ]]; then
    printf 'CI passed for %s: %s\n' "$commit" "$run"
    exit 0
  fi
done

printf 'No successful CI run for %s (%s). Let CI pass via a push or workflow_dispatch for this commit, then rerun Release.\n' "$tag" "$commit" >&2
exit 1
