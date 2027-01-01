#!/bin/sh
# Print the section of CHANGELOG.md for a version, as the notes of its release:
#   sh .github/scripts/release_notes.sh v0.1.0
# No section, or an empty one, is an error: a release without notes is a mistake.
set -eu

version=${1#v}
notes=$(awk -v head="## [$version]" '
	index($0, "## [") == 1 { on = (index($0, head) == 1); next }
	on
' CHANGELOG.md)
if [ -z "$(printf '%s' "$notes" | tr -d '[:space:]')" ]; then
	echo "release_notes.sh: CHANGELOG.md has nothing under [$version]" >&2
	exit 1
fi
printf '%s\n' "$notes"
