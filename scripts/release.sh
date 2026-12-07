#!/usr/bin/env bash
# One release, from this checkout.
#
#   bash scripts/release.sh X.Y.Z [--publish] [--check-only]
#
# Without --publish it changes nothing outside dist/ (git-ignored). It
#   - refuses a dirty tree and a version that is not X.Y.Z,
#   - builds the page (npm ci && npm run build in web/),
#   - writes the Windows resources (icon, version information, manifest) with the version
#     (go run ./scripts/winres) and puts the committed ones back when it ends,
#   - builds windows/amd64 and linux/amd64 with the version set by -ldflags -X, -trimpath:
#     durablebrowsers.exe (a console program: the CLI, the daemon, the MCP bridge) and its
#     launcher durablebrowsersw.exe (GUI subsystem: the Start menu and logon entries start
#     it, and it starts durablebrowsers.exe without a console),
#   - signs the Windows exes when a certificate is configured (see "Signing"),
#   - builds the one-file setup durablebrowsers-setup-X.Y.Z.exe (GUI subsystem) with both
#     signed exes inside, and signs it,
#   - makes the zip (durablebrowsers.exe, durablebrowsersw.exe, install.cmd), SHA256SUMS
#     and the winget manifests, all in dist/X.Y.Z/.
# With --publish it also tags vX.Y.Z, pushes the tag, runs scripts/release-gitlab.sh for the
# maintainers' own forge when that file is there (it is not part of the public source),
# publishes this commit's source on the public GitHub repository (DURABLEBROWSERS_GITHUB_REPO,
# default FichtelSystems/durablebrowsers) with scripts/publish-source.sh, and then makes the
# release there on that commit with `gh release create`, where anyone can download it.
# --check-only stops after the checks (the script's own test uses it).
#
# Signing: set DURABLEBROWSERS_SIGN_PFX to a .pfx file and DURABLEBROWSERS_SIGN_PASSWORD_ENV to
# the NAME of the variable that holds its password. The password is read from the environment
# inside PowerShell and never put on a command line or printed. Timestamp server:
# DURABLEBROWSERS_SIGN_TIMESTAMP (default http://timestamp.digicert.com).
#
# Winget: DURABLEBROWSERS_DOWNLOAD_BASE is the folder URL the zip will be downloaded from,
# by default the GitHub release's downloads (see packaging/winget/README.md).
set -euo pipefail
cd "$(dirname "$0")/.."

github_repo="${DURABLEBROWSERS_GITHUB_REPO:-FichtelSystems/durablebrowsers}"
version=""
publish=0
check_only=0
for a in "$@"; do
  case "$a" in
  --publish) publish=1 ;;
  --check-only) check_only=1 ;;
  -*)
    echo "release: unknown flag $a" >&2
    exit 2
    ;;
  *)
    if [ -n "$version" ]; then
      echo "release: one version only" >&2
      exit 2
    fi
    version="$a"
    ;;
  esac
done

if ! [[ "$version" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "release: the version must be X.Y.Z, got '${version}'" >&2
  echo "usage: bash scripts/release.sh X.Y.Z [--publish]" >&2
  exit 2
fi
if [ -n "$(git status --porcelain)" ]; then
  echo "release: the tree is not clean; commit or remove these first:" >&2
  git status --short >&2
  exit 1
fi
if [ "$publish" = 1 ] && git rev-parse -q --verify "refs/tags/v$version" >/dev/null; then
  echo "release: tag v$version exists" >&2
  exit 1
fi
# gh: the GitHub CLI, on the PATH or where its installer puts it on Windows.
gh_bin=""
if command -v gh >/dev/null 2>&1; then
  gh_bin=gh
elif [ -x "/c/Program Files/GitHub CLI/gh.exe" ]; then
  gh_bin="/c/Program Files/GitHub CLI/gh.exe"
fi
if [ "$publish" = 1 ] && [ "$check_only" = 0 ]; then
  if [ -z "$gh_bin" ] || ! "$gh_bin" auth status >/dev/null 2>&1; then
    echo "release: --publish also publishes to GitHub ($github_repo): install the GitHub CLI and run 'gh auth login' first" >&2
    exit 1
  fi
fi
if [ "$check_only" = 1 ]; then
  echo "release: checks ok for $version"
  exit 0
fi

out="dist/$version"
rm -rf "$out"
mkdir -p "$out/stage"

echo "== the page"
(cd web && npm ci --no-audit --no-fund && npm run build)

payload=cmd/durablebrowsers-setup/payload
# The resources with the release's version and the setup's payload are this build's
# alone: the committed resources come back and the payload goes, however the script ends.
restore() {
  git checkout -- cmd/durablebrowsers/rsrc_windows_amd64.syso cmd/durablebrowsersw/rsrc_windows_amd64.syso \
    cmd/durablebrowsers-setup/rsrc_windows_amd64.syso 2>/dev/null || true
  rm -f "$payload/durablebrowsers.exe" "$payload/durablebrowsersw.exe"
}
trap restore EXIT

echo "== the resources"
go run ./scripts/winres -version "$version"

echo "== the binaries"
ldflags="-s -w -X main.Version=$version"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/stage/durablebrowsers.exe" ./cmd/durablebrowsers
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags -H=windowsgui" -o "$out/stage/durablebrowsersw.exe" ./cmd/durablebrowsersw
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags" -o "$out/durablebrowsers-$version-linux-amd64" ./cmd/durablebrowsers

# sign FILE... signs each exe when a certificate is configured.
signing=0
if [ -n "${DURABLEBROWSERS_SIGN_PFX:-}" ] && [ -n "${DURABLEBROWSERS_SIGN_PASSWORD_ENV:-}" ]; then
  if ! command -v powershell >/dev/null 2>&1; then
    echo "release: signing is configured but powershell is not here" >&2
    exit 1
  fi
  signing=1
fi
sign() {
  if [ "$signing" = 0 ]; then
    echo "not signed: $(basename "$1") (DURABLEBROWSERS_SIGN_PFX and DURABLEBROWSERS_SIGN_PASSWORD_ENV are not both set; Windows shows SmartScreen for an unsigned exe)"
    return
  fi
  # The script text holds no secret: it reads the variables itself.
  powershell -NoProfile -NonInteractive -Command '
    $ErrorActionPreference = "Stop"
    $pw = [Environment]::GetEnvironmentVariable($env:DURABLEBROWSERS_SIGN_PASSWORD_ENV)
    if (-not $pw) { throw "the variable named by DURABLEBROWSERS_SIGN_PASSWORD_ENV is empty" }
    $ts = $env:DURABLEBROWSERS_SIGN_TIMESTAMP
    if (-not $ts) { $ts = "http://timestamp.digicert.com" }
    $cert = New-Object System.Security.Cryptography.X509Certificates.X509Certificate2($env:DURABLEBROWSERS_SIGN_PFX, $pw)
    $r = Set-AuthenticodeSignature -FilePath $args[0] -Certificate $cert -HashAlgorithm SHA256 -TimestampServer $ts
    if ($r.Status -ne "Valid") { throw "signing failed: $($r.Status)" }
  ' "$1"
  echo "$(basename "$1") signed"
}

echo "== signing"
sign "$out/stage/durablebrowsers.exe"
sign "$out/stage/durablebrowsersw.exe"

echo "== the setup"
setup="durablebrowsers-setup-$version.exe"
cp "$out/stage/durablebrowsers.exe" "$out/stage/durablebrowsersw.exe" "$payload/"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$ldflags -H=windowsgui" -o "$out/$setup" ./cmd/durablebrowsers-setup
rm -f "$payload/durablebrowsers.exe" "$payload/durablebrowsersw.exe"
sign "$out/$setup"

echo "== the zip"
zip="durablebrowsers-$version-windows-amd64.zip"
cp packaging/install.cmd "$out/stage/install.cmd"
go run ./scripts/zipdir "$out/$zip" "$out/stage/durablebrowsers.exe" "$out/stage/durablebrowsersw.exe" "$out/stage/install.cmd"
rm -rf "$out/stage"

echo "== the winget manifests"
base="${DURABLEBROWSERS_DOWNLOAD_BASE:-https://github.com/$github_repo/releases/download/v$version}"
zipsum=$(sha256sum "$out/$zip" | cut -d' ' -f1)
mkdir -p "$out/winget"
for f in packaging/winget/*.yaml; do
  sed -e "s|@VERSION@|$version|g" -e "s|@URL@|$base/$zip|g" -e "s|@SHA256@|$zipsum|g" \
    -e "s|@DATE@|$(date -u +%Y-%m-%d)|g" "$f" >"$out/winget/$(basename "$f")"
done
cp packaging/winget/README.md "$out/winget/README.md"

echo "== checksums"
(cd "$out" && sha256sum "$setup" "$zip" "durablebrowsers-$version-linux-amd64" >SHA256SUMS && cat SHA256SUMS)

if [ "$publish" = 1 ]; then
  echo "== publishing v$version"
  git tag -a "v$version" -m "durablebrowsers $version"
  git push origin "v$version"
  if [ -f scripts/release-gitlab.sh ]; then
    bash scripts/release-gitlab.sh "$version" "$out/$setup" "$out/$zip" "$out/durablebrowsers-$version-linux-amd64" "$out/SHA256SUMS"
  fi
  # The source first: the release's tag is then made on the commit that holds this source.
  echo "== publishing the source of v$version on GitHub"
  bash scripts/publish-source.sh "$version" --publish
  echo "== publishing v$version on GitHub ($github_repo)"
  "$gh_bin" release create "v$version" --repo "$github_repo" --target main --title "durablebrowsers $version" --latest \
    --notes "durablebrowsers $version. Windows: run $setup (it upgrades an older install that runs; the files are not signed, so SmartScreen asks: More info, Run anyway). Or unzip and run install.cmd. Checksums in SHA256SUMS." \
    "$out/$setup" "$out/$zip" "$out/durablebrowsers-$version-linux-amd64" "$out/SHA256SUMS"
  echo "public download: https://github.com/$github_repo/releases/tag/v$version"
fi
echo "release $version ready in $out"
