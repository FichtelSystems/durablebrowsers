#!/usr/bin/env bash
# The proof of M1 on the built binary (M1, second proof):
#
#   bash scripts/m1-proof.sh [--long] [BINARY]
#
# Builds the binary (or takes BINARY) and runs TestRealDurable and
# TestRealThirtyUnderFive against it: each test starts `BINARY serve` on a
# temporary data folder and port 0 as a daemon of its own, on real headless
# Chrome, and ends it. Prints the numbers. Without --long the thirty sessions
# are called for a minute, with it for the ten minutes of the proof
# (DURABLEBROWSERS_M1_PROOF=1).
#
# It starts browsers: run it alone, never beside another real suite.
set -euo pipefail
cd "$(dirname "$0")/.."

long=""
if [ "${1:-}" = "--long" ]; then
  long=1
  shift
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bin="${1:-}"
if [ -z "$bin" ]; then
  exe=durablebrowsers
  [ "$(go env GOOS)" = windows ] && exe=durablebrowsers.exe
  bin="$work/$exe"
  echo "building $bin"
  go build -o "$bin" ./cmd/durablebrowsers
fi
# A path the Go programs read as one, also from Git Bash on Windows.
if command -v cygpath >/dev/null 2>&1; then
  bin=$(cygpath -m "$bin")
fi
"$bin" version

timeout=10m
if [ -n "$long" ]; then
  export DURABLEBROWSERS_M1_PROOF=1
  timeout=25m
fi
export DURABLEBROWSERS_REAL_CHROME=1
export DURABLEBROWSERS_BIN="$bin"

started=$(date +%s)
set +e
go test -count=1 -v -timeout "$timeout" -run '^TestReal(Durable|ThirtyUnderFive)$' ./cmd/durablebrowsers >"$work/out.txt" 2>&1
code=$?
set -e
grep -E 'M1 proof|thirty sessions opened|^(---|===) |^(ok|FAIL)|_test\.go:[0-9]+: ' "$work/out.txt" | grep -v '^=== RUN' || true
echo "took $(( $(date +%s) - started )) s"
if [ "$code" -ne 0 ]; then
  echo "the proof failed; the whole output:"
  cat "$work/out.txt"
fi
exit "$code"
