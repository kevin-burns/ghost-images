#!/usr/bin/env bash
# Refuse lint and security suppressions in Go code and in the golangci-lint config.
# The rule is "fix the call". nolintlint only checks how a suppression is written, so it
# does not enforce this. Scans every tracked and staged file, not just added lines: the tree
# has no suppressions, so any hit is new. Used by pre-commit and by CI.
set -uo pipefail

inline='//[[:space:]]*nolint|#[[:space:]]*nosec|//[[:space:]]*lint:(file-)?ignore'
config='^[[:space:]]*(-[[:space:]]*)?(excludes|rules|presets|disable|exclude-[a-z-]+):'

check() {
  git grep --cached -nEi "$1" -- "$2"
  local rc=$?
  # git grep: 0 = match, 1 = no match, anything else = the scan itself failed.
  case $rc in
    1) return 0 ;;
    0) return 1 ;;
    *) echo "no-suppressions: git grep failed ($rc); refusing" >&2; return 1 ;;
  esac
}

bad=0
check "$inline" '*.go' || bad=1
check "$config" '.golangci.y*ml' || bad=1
if [ "$bad" -ne 0 ]; then
  echo "no-suppressions: fix what the linter points at instead of silencing it." >&2
fi
exit "$bad"
