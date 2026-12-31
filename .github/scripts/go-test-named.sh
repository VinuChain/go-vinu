#!/usr/bin/env bash
# Runs the named tests of one package and fails unless every one of them ran and
# passed. `go test -run` alone succeeds when no test matches, so a renamed test
# would silently drop out of CI.
#
# Usage: go-test-named.sh [go test flags] <package> -- <test name>...
set -euo pipefail

args=()
while [ $# -gt 0 ] && [ "$1" != "--" ]; do
  args+=("$1")
  shift
done
if [ $# -lt 2 ]; then
  echo "usage: $0 [go test flags] <package> -- <test name>..." >&2
  exit 2
fi
shift

out=$(mktemp)
trap 'rm -f "$out"' EXIT
names=$(IFS='|'; echo "$*")
go test -v -run "^($names)\$" "${args[@]}" 2>&1 | tee "$out"

missing=0
for name in "$@"; do
  if ! grep -q "^--- PASS: $name " "$out"; then
    echo "error: $name did not run and pass" >&2
    missing=1
  fi
done
exit $missing
