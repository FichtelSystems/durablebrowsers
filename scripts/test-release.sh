#!/usr/bin/env bash
# The dry parts of scripts/release.sh: a bad version and a dirty tree are refused, a good
# version on a clean tree passes the checks. Runs the script in a temporary repository with
# --check-only, so nothing is built and the real tree is not touched.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir "$tmp/scripts"
cp "$here/release.sh" "$tmp/scripts/release.sh"
cd "$tmp"
git init -q .
git -c user.name=t -c user.email=t@t add -A
git -c user.name=t -c user.email=t@t commit -q -m init

rel() { bash scripts/release.sh "$@" 2>&1; }
fail() {
  echo "test-release: $*" >&2
  exit 1
}

for bad in "" 1.2 1.2.3.4 v1.2.3 1.2.x 01.2.3 0.0.0-test; do
  if rel "$bad" --check-only >/dev/null; then fail "version '$bad' was accepted"; fi
done
rel 1.2.3 --check-only | grep -q "checks ok" || fail "a good version on a clean tree was refused"
if rel 1.2.3 --bogus >/dev/null; then fail "an unknown flag was accepted"; fi

echo x >untracked.txt
out=$(rel 1.2.3 --check-only) && fail "a dirty tree (untracked file) was accepted"
echo "$out" | grep -q "not clean" || fail "dirty tree: wrong message: $out"
rm untracked.txt
echo y >>scripts/release.sh
rel 1.2.3 --check-only >/dev/null && fail "a dirty tree (modified file) was accepted"
echo "test-release ok"
