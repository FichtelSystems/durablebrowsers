#!/usr/bin/env bash
# The offline parts of scripts/publish-source.sh: a bad version is refused, the export leaves out
# the internal files and keeps the public ones, and a tree that names an internal host, tool or
# person is refused with the file printed. Runs the script in a temporary repository without
# --publish, so there is no network and the real tree is not touched.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
git init -q .
mkdir -p scripts docs .claude cmd
cp "$here/publish-source.sh" scripts/publish-source.sh
for f in .fsal.json AGENTS.md CLAUDE.md docs/plan.md .gitlab-ci.yml .claude/settings.json scripts/wiki.sh scripts/test-wiki.sh scripts/release-gitlab.sh; do
  echo "internal" >"$f"
done
echo "dist/" >.gitignore
echo "# public" >README.md
echo "package main" >cmd/main.go
echo "see the wiki" >docs/notes.md
git add -A
git -c user.name=t -c user.email=t@t commit -q -m init

pub() { bash scripts/publish-source.sh "$@" 2>&1; }
fail() {
  echo "test-publish-source: $*" >&2
  exit 1
}

for bad in "" 1.2 v1.2.3 1.2.x 0.0.0-test; do
  if pub "$bad" >/dev/null; then fail "version '$bad' was accepted"; fi
done
if pub 1.2.3 --bogus >/dev/null; then fail "an unknown flag was accepted"; fi

out=$(pub 1.2.3) || fail "a clean tree was refused: $out"
echo "$out" | grep -q "dist/1.2.3/source" || fail "it did not say where the tree is: $out"
src=dist/1.2.3/source
for f in .fsal.json AGENTS.md CLAUDE.md docs/plan.md .gitlab-ci.yml .claude scripts/wiki.sh scripts/test-wiki.sh scripts/release-gitlab.sh; do
  [ ! -e "$src/$f" ] || fail "$f is in the export"
done
for f in README.md cmd/main.go docs/notes.md scripts/publish-source.sh; do
  [ -f "$src/$f" ] || fail "$f is not in the export"
done

# Each internal name, built from pieces so that this file does not name them itself.
planted=(
  "fichtelsystems""."de
  "git."fichtelsystems"."de/x
  "Net""Bird"
  "g""lab release"
  "C:\\Users\\"d"w\\Desktop"
  "mail "d"w@example.org"
)
for word in "${planted[@]}"; do
  echo "$word" >cmd/leak.go
  git add -A
  git -c user.name=t -c user.email=t@t commit -q -m "leak"
  out=$(pub 1.2.3) && fail "'$word' was accepted"
  echo "$out" | grep -q "cmd/leak.go" || fail "'$word': the file was not printed: $out"
  git rm -q -f cmd/leak.go
  git -c user.name=t -c user.email=t@t commit -q -m "no leak"
done
# A reference to a file the export does not have is refused too.
for ref in "see AGENT""S.md" "docs/pla""n.md" "[the plan](../pla""n.md)"; do
  echo "$ref" >cmd/ref.go
  git add -A
  git -c user.name=t -c user.email=t@t commit -q -m "ref"
  out=$(pub 1.2.3) && fail "reference '$ref' was accepted"
  echo "$out" | grep -q "cmd/ref.go" || fail "reference '$ref': the file was not printed: $out"
  git rm -q -f cmd/ref.go
  git -c user.name=t -c user.email=t@t commit -q -m "no ref"
done
# A word that only looks like one is fine.
echo "the glabella and a gitlab profile" >cmd/ok.go
git add -A
git -c user.name=t -c user.email=t@t commit -q -m ok
out=$(pub 1.2.3) || fail "a harmless word was refused: $out"
echo "test-publish-source ok"
