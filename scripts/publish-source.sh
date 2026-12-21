#!/usr/bin/env bash
# The source of one release, for the public GitHub repository.
#
#   bash scripts/publish-source.sh X.Y.Z [--publish]
#
# Without --publish it changes nothing outside dist/ (git-ignored). It
#   - exports HEAD with `git archive` into dist/X.Y.Z/source,
#   - removes the files that are for the maintainers only (see "internal" below),
#   - refuses to go on when the exported tree still names an internal host, tool or person
#     (it prints the files), and says where the tree is.
# With --publish it also clones the public repository (DURABLEBROWSERS_GITHUB_REPO, default
# FichtelSystems/durablebrowsers) into dist/github-source (or reuses that clone), replaces its
# whole tree except .git with the export, makes ONE commit "durablebrowsers X.Y.Z" and pushes
# it to main. The commit's author and committer are the GitHub account that `gh` is logged in
# as, with its no-reply address (id+login@users.noreply.github.com), never the git config's
# name or email. The repository keeps one commit per release and none of this repository's
# history.
#
# `scripts/release.sh --publish` runs this with --publish after the GitHub release.
set -euo pipefail
cd "$(dirname "$0")/.."

github_repo="${DURABLEBROWSERS_GITHUB_REPO:-FichtelSystems/durablebrowsers}"
version=""
publish=0
for a in "$@"; do
  case "$a" in
  --publish) publish=1 ;;
  -*)
    echo "publish-source: unknown flag $a" >&2
    exit 2
    ;;
  *)
    if [ -n "$version" ]; then
      echo "publish-source: one version only" >&2
      exit 2
    fi
    version="$a"
    ;;
  esac
done
if ! [[ "$version" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "publish-source: the version must be X.Y.Z, got '${version}'" >&2
  echo "usage: bash scripts/publish-source.sh X.Y.Z [--publish]" >&2
  exit 2
fi

# internal: what stays in the maintainers' repository.
internal=(
  AGENTS.md
  CLAUDE.md
  docs/plan.md
  .gitlab-ci.yml
  .fsal.json
  .gitlab
  .claude
  .scratch
  scripts/wiki.sh
  scripts/test-wiki.sh
  scripts/release-gitlab.sh
)

# The words that must not be in the public tree. The brackets keep this file from matching
# itself; each pattern is case-insensitive.
banned=(
  'fichtelsystems[.]de'
  'netbir[d]'
  '\bgla[b]\b'
  'C:[\\/]+Users[\\/]+d[w]\b'
  'd[w]@'
)

gh_bin=""
if command -v gh >/dev/null 2>&1; then
  gh_bin=gh
elif [ -x "/c/Program Files/GitHub CLI/gh.exe" ]; then
  gh_bin="/c/Program Files/GitHub CLI/gh.exe"
fi
if [ "$publish" = 1 ]; then
  if [ -z "$gh_bin" ] || ! "$gh_bin" auth status >/dev/null 2>&1; then
    echo "publish-source: --publish needs the GitHub CLI logged in ('gh auth login')" >&2
    exit 1
  fi
fi

out="dist/$version"
src="$out/source"
rm -rf "$src"
mkdir -p "$src"
git archive HEAD | tar -x -C "$src"
for f in "${internal[@]}"; do
  rm -rf "${src:?}/$f"
done

hits=""
for p in "${banned[@]}"; do
  found=$(grep -rIilE -e "$p" "$src" || true)
  if [ -n "$found" ]; then
    hits="$hits$found"$'\n'
  fi
done
if [ -n "$hits" ]; then
  echo "publish-source: the exported tree names something internal; these files:" >&2
  echo "$hits" | sort -u | sed '/^$/d; s|^'"$src"'/|  |' >&2
  exit 1
fi
echo "publish-source: no internal names in the export"

# A file that points at one the export does not have is a dead reference: refused too. This
# script and its test name the files, so they are not read.
dead=$(grep -rIlE 'AGENTS[.]md|plan[.]md' "$src" \
  --exclude=publish-source.sh --exclude=test-publish-source.sh || true)
if [ -n "$dead" ]; then
  echo "publish-source: these exported files refer to AGENTS.md or the plan, which are not exported:" >&2
  echo "$dead" | sed "s|^$src/|  |" >&2
  exit 1
fi

if [ "$publish" = 0 ]; then
  echo "source $version ready in $src (not published)"
  exit 0
fi

# The commit is made by the account gh is logged in as.
gh_id=$("$gh_bin" api user --jq .id)
gh_login=$("$gh_bin" api user --jq .login)
if [ -z "$gh_id" ] || [ -z "$gh_login" ]; then
  echo "publish-source: could not read the GitHub user from gh" >&2
  exit 1
fi
export GIT_AUTHOR_NAME="FichtelSystems" GIT_COMMITTER_NAME="FichtelSystems"
export GIT_AUTHOR_EMAIL="$gh_id+$gh_login@users.noreply.github.com"
export GIT_COMMITTER_EMAIL="$GIT_AUTHOR_EMAIL"
# gh answers git's credential requests, so no token is on a command line or in a URL.
cred="!\"$gh_bin\" auth git-credential"
g() { git -c credential.helper= -c "credential.helper=$cred" "$@"; }

clone="dist/github-source"
if [ -d "$clone/.git" ]; then
  g -C "$clone" fetch -q origin
  g -C "$clone" checkout -q -B main origin/main
else
  rm -rf "$clone"
  g clone -q "https://github.com/$github_repo" "$clone"
  g -C "$clone" checkout -q -B main "origin/main" 2>/dev/null || g -C "$clone" checkout -q -B main
fi
find "$clone" -mindepth 1 -maxdepth 1 ! -name .git -exec rm -rf {} +
cp -a "$src"/. "$clone"/
g -C "$clone" add -A
if g -C "$clone" diff --cached --quiet; then
  echo "publish-source: the public source is already this tree; nothing to push"
  exit 0
fi
g -C "$clone" commit -q -m "durablebrowsers $version"
g -C "$clone" push origin main
echo "public source: https://github.com/$github_repo (durablebrowsers $version)"
