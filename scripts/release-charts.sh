#!/usr/bin/env bash
#
# Release one or more charts from main, each with its own GitHub release.
#
#   scripts/release-charts.sh CHART=VERSION...            tag main, which starts
#                                                        publishing the charts,
#                                                        and create draft releases
#   scripts/release-charts.sh --publish CHART=VERSION...  check that the charts are
#                                                        published and signed, then
#                                                        publish the drafts
#   scripts/release-charts.sh --dry-run CHART=VERSION...  run the checks only
#
# CHART is hermetiq, buildbarn or bb-worker-operator, for example:
#
#   scripts/release-charts.sh bb-worker-operator=1.1.0 buildbarn=1.2.0
#   scripts/release-charts.sh --publish bb-worker-operator=1.1.0 buildbarn=1.2.0
#
# Each release is tagged <chart>-v<version>, titled "<Chart name> <version>" and
# uses releases/<chart>-<version>.md as its notes. Pushing the tag makes the
# hermetiq-k8s Buildkite pipeline package, sign and push that chart to
# ghcr.io/hermetiq. Only a Hermetiq release is marked latest when published;
# the Buildbarn and BB Worker Operator releases never are.

set -euo pipefail
cd "$(dirname "$0")/.."

REPO=Hermetiq/hermetiq-k8s

usage() {
  echo "usage: $0 [--publish | --dry-run] CHART=VERSION..." >&2
  echo "  CHART: hermetiq, buildbarn or bb-worker-operator" >&2
  exit 2
}

title_of() {
  case "$1" in
    hermetiq) echo "Hermetiq" ;;
    buildbarn) echo "Buildbarn" ;;
    bb-worker-operator) echo "BB Worker Operator" ;;
    *) return 1 ;;
  esac
}

mode=create
case "${1:-}" in
  --publish) mode=publish; shift ;;
  --dry-run) mode=dry-run; shift ;;
  -h | --help) usage ;;
esac
[[ $# -gt 0 ]] || usage

# chart|version|tag|title|notes
RELEASES=()
seen=" "
for arg in "$@"; do
  [[ "$arg" == *=* ]] || usage
  chart="${arg%%=*}"
  version="${arg#*=}"
  title="$(title_of "$chart")" || { echo "error: unknown chart '$chart'" >&2; usage; }
  if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
    echo "error: '$version' is not a chart version such as 1.2.0" >&2
    exit 2
  fi
  [[ "$seen" != *" $chart "* ]] || { echo "error: $chart is named twice" >&2; exit 2; }
  seen+="$chart "
  RELEASES+=("$chart|$version|$chart-v$version|$title $version|releases/$chart-$version.md")
done

# Prints "draft" or "published" and the URL of the release for a tag, if any.
release_state() {
  gh api "repos/$REPO/releases" --paginate \
    --jq ".[] | select(.tag_name == \"$1\") | (if .draft then \"draft\" else \"published\" end) + \" \" + .html_url"
}

if [[ "$mode" == publish ]]; then
  command -v cosign >/dev/null || { echo "error: cosign is needed to verify the charts" >&2; exit 1; }
  for entry in "${RELEASES[@]}"; do
    IFS='|' read -r chart version tag title notes <<<"$entry"
    state="$(release_state "$tag")"
    if [[ "$state" != draft* ]]; then
      echo "error: no draft release for $tag (found: ${state:-none}); run $0 ${*} first" >&2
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
    latest=false
    [[ "$chart" == hermetiq ]] && latest=true
    gh release edit "$tag" --repo "$REPO" --draft=false --latest="$latest"
    echo "Published $title (latest: $latest)"
  done
  exit 0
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
    echo "publish a draft with: $0 --publish $*" >&2
    exit 1
  fi
  # A tag that already exists must point at this commit: the publish job
  # packages the chart from the tagged commit.
  remote="$(git ls-remote --tags origin "refs/tags/$tag" | awk '{print $1}')"
  if [[ -n "$remote" && "$remote" != "$head" ]]; then
    echo "error: tag $tag already exists at $remote, not at HEAD $head" >&2
    exit 1
  fi
  echo "ok: $title from $head, notes $notes"
done

if [[ "$mode" == dry-run ]]; then
  echo "Dry run: no tags pushed and no releases created."
  exit 0
fi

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
echo "Drafts created. When the charts' Buildkite builds have passed, run:"
echo "  $0 --publish $*"
