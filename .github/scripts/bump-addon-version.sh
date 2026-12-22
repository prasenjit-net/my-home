#!/usr/bin/env bash
# Points the Home Assistant add-on at a released version: sets `version` in
# my_home/config.yaml, which must name an image tag that exists, and adds the
# changes since the previous release to my_home/CHANGELOG.md.
#
# usage: bump-addon-version.sh <version, such as 1.4.3> [previous-tag]
#
# Run it after the release's images are published, so the Supervisor never
# sees a version it cannot pull. It does nothing if the version is already set.
set -euo pipefail

version="${1:?usage: bump-addon-version.sh <version> [previous-tag]}"
previous="${2:-}"
version="${version#v}"
if ! [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "not a version: $version" >&2
  exit 1
fi

config="my_home/config.yaml"
changelog="my_home/CHANGELOG.md"

if grep -qE "^version: \"$version\"$" "$config"; then
  echo "the add-on is already at $version"
  exit 0
fi

# sed -i differs between GNU and BSD, so write a new file.
tmp="$(mktemp)"
sed -E "s/^version: \".*\"$/version: \"$version\"/" "$config" >"$tmp"
if ! grep -qE "^version: \"$version\"$" "$tmp"; then
  echo "could not set the version in $config" >&2
  exit 1
fi
cat "$tmp" >"$config"

if [ -n "$previous" ]; then
  range="$previous..v$version"
else
  range="v$version"
fi
changes="$(git log --no-merges --pretty='- %s' "$range" 2>/dev/null | grep -viE '^- (docs|test|chore)(\(.*\))?:' || true)"
[ -n "$changes" ] || changes="- Maintenance release."

{
  echo "# Changelog"
  echo
  echo "## $version"
  echo
  echo "$changes"
  tail -n +2 "$changelog"
} >"$tmp"
cat "$tmp" >"$changelog"
rm -f "$tmp"
echo "the add-on is now at $version"
