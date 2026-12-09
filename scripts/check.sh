#!/usr/bin/env bash
# The done check.
#
#   bash scripts/check.sh        Go: format, vet (also for Linux), tests on the fake browser
#   bash scripts/check.sh web    the same, then the page's checks in web/
#   bash scripts/check.sh real   the same, then the tests that start a real Chrome
#
# The format step reads only the repo's own files: `gofmt -l .` would also walk
# .scratch/ and the worktrees of other sessions.
set -euo pipefail
cd "$(dirname "$0")/.."

unformatted=$(git ls-files -co --exclude-standard '*.go' | xargs -r gofmt -l)
if [ -n "$unformatted" ]; then
  echo "not formatted:"
  echo "$unformatted"
  exit 1
fi
go vet ./...
GOOS=linux GOARCH=amd64 go vet ./...
go test ./...
bash scripts/test-release.sh
bash scripts/test-publish-source.sh
# The public source has no wiki script (publish-source.sh leaves it out).
if [ -f scripts/test-wiki.sh ]; then
  bash scripts/test-wiki.sh
fi

case "${1:-}" in
web)
  cd web
  # A rebase can bring new packages: install again whenever the lock file
  # differs from the one the last install used.
  if ! cmp -s package-lock.json node_modules/.lock-of-last-ci 2>/dev/null; then
    npm ci --no-audit --no-fund
    cp package-lock.json node_modules/.lock-of-last-ci
  fi
  npm run check
  npm test
  npm run build
  npm run build:mock
  cd ..
  # The page in a headless Chrome (internal/web/webtest): the mock build on every route, the walk of the
  # built page on a daemon with the fake browser, and the page's budgets. About a minute, one Chrome at a time.
  DURABLEBROWSERS_REAL_CHROME=1 go test -count=1 -p 1 \
    -run '^TestPage(ChecksCatch|Mock|Walk|ThirtyStillTiles|FirstStateOfALargeBoard)$' ./internal/web/webtest ./internal/api
  ;;
real)
  # TestRealThirtyUnderFive loads the machine with five browsers for about 90 s:
  # it runs alone, after the other real tests, never beside them.
  # The same holds for TestRealBench below.
  DURABLEBROWSERS_REAL_CHROME=1 go test -count=1 -run Real -skip '^(TestRealThirtyUnderFive|TestRealBench)$' ./...
  DURABLEBROWSERS_REAL_CHROME=1 go test -count=1 -run '^TestRealThirtyUnderFive$' ./cmd/durablebrowsers
  # TestRealBench holds the budget table (docs/budgets.md): thirty live browsers, timed,
  # so it too runs alone.
  DURABLEBROWSERS_REAL_CHROME=1 go test -count=1 -timeout 15m -run '^TestRealBench$' ./cmd/durablebrowsers
  ;;
esac
echo "done check ok"
