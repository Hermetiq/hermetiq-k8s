#!/usr/bin/env bash
#
# Release the Buildbarn chart 1.2.0 and the BB Worker Operator chart 1.1.0 from
# main, each with its own GitHub release.
#
#   ./release-buildbarn-1.2.0.sh            tag main, which starts publishing
#                                           the charts, and create the drafts
#   ./release-buildbarn-1.2.0.sh --publish  check that both charts are
#                                           published and signed, then publish
#                                           the drafts
#
# Pushing a buildbarn-v* or bb-worker-operator-v* tag makes the hermetiq-k8s
# Buildkite pipeline package, sign and push that chart to ghcr.io/hermetiq.
# The releases are not marked latest, which stays with the Hermetiq release.

set -euo pipefail
cd "$(dirname "$0")"

REPO=Hermetiq/hermetiq-k8s
# chart|version|tag|title|notes
RELEASES=(
  "bb-worker-operator|1.1.0|bb-worker-operator-v1.1.0|BB Worker Operator 1.1.0|releases/bb-worker-operator-1.1.0.md"
  "buildbarn|1.2.0|buildbarn-v1.2.0|Buildbarn 1.2.0|releases/buildbarn-1.2.0.md"
)

# Prints "draft" or "published" and the URL of the release for a tag, if any.
release_state() {
  gh api "repos/$REPO/releases" --paginate \
    --jq ".[] | select(.tag_name == \"$1\") | (if .draft then \"draft\" else \"published\" end) + \" \" + .html_url"
}

if [[ "${1:-}" == "--publish" ]]; then
  command -v cosign >/dev/null || { echo "error: cosign is needed to verify the charts" >&2; exit 1; }
  for entry in "${RELEASES[@]}"; do
    IFS='|' read -r chart version tag title notes <<<"$entry"
    state="$(release_state "$tag")"
    if [[ "$state" != draft* ]]; then
      echo "error: no draft release for $tag (found: ${state:-none}); run $0 first" >&2
      exit 1
    fi
    # The release notes tell users to install this version, so it has to be
    # on ghcr.io, and signed, before the release is published.
    echo "Verifying ghcr.io/hermetiq/$chart:$version"
    if ! cosign verify --key cosign.pub "ghcr.io/hermetiq/$chart:$version" >/dev/null; then
      echo "error: ghcr.io/hermetiq/$chart:$version is missing or its signature doesn't verify;" >&2
      echo "check the Buildkite build of tag $tag" >&2
      exit 1
    fi
  done
  for entry in "${RELEASES[@]}"; do
    IFS='|' read -r chart version tag title notes <<<"$entry"
    gh release edit "$tag" --repo "$REPO" --draft=false --latest=false
  done
  exit 0
fi

if [[ -n "${1:-}" ]]; then
  echo "usage: $0 [--publish]" >&2
  exit 2
fi

# The tags are created at HEAD, so HEAD must be the commit being released.
git fetch --quiet origin main
head="$(git rev-parse HEAD)"
if [[ "$head" != "$(git rev-parse origin/main)" ]]; then
  echo "error: HEAD is not origin/main; check out main and pull first" >&2
  exit 1
fi
if [[ -n "$(git status --porcelain --untracked-files=no)" ]]; then
  echo "error: tracked files have uncommitted changes" >&2
  exit 1
fi

for entry in "${RELEASES[@]}"; do
  IFS='|' read -r chart version tag title notes <<<"$entry"
  chart_version="$(awk '$1 == "version:" { gsub(/["'\'']/, "", $2); print $2; exit }' "charts/$chart/Chart.yaml")"
  if [[ "$chart_version" != "$version" ]]; then
    echo "error: charts/$chart/Chart.yaml has version $chart_version, not $version" >&2
    exit 1
  fi
  [[ -f "$notes" ]] || { echo "error: $notes is missing" >&2; exit 1; }
  # gh creates a second draft for a tag that already has one, so stop here.
  existing="$(release_state "$tag")"
  if [[ -n "$existing" ]]; then
    echo "error: a release for $tag already exists:" >&2
    echo "$existing" >&2
    echo "publish a draft with: $0 --publish" >&2
    exit 1
  fi
  # A tag that already exists must point at this commit: the publish job
  # packages the chart from the tagged commit.
  remote="$(git ls-remote --tags origin "refs/tags/$tag" | awk '{print $1}')"
  if [[ -n "$remote" && "$remote" != "$head" ]]; then
    echo "error: tag $tag already exists at $remote, not at HEAD $head" >&2
    exit 1
  fi
done

for entry in "${RELEASES[@]}"; do
  IFS='|' read -r chart version tag title notes <<<"$entry"
  if [[ -z "$(git ls-remote --tags origin "refs/tags/$tag")" ]]; then
    git tag "$tag" "$head"
    git push origin "refs/tags/$tag"
    echo "Pushed $tag; Buildkite publishes charts/$chart $version from it"
  fi
  gh release create "$tag" \
    --repo "$REPO" \
    --verify-tag \
    --title "$title" \
    --notes-file "$notes" \
    --draft \
    --latest=false
done

echo
echo "Drafts created. When both charts' Buildkite builds have passed, run:"
echo "  $0 --publish"
