# winget manifests

Templates of the three manifests winget wants (version, installer, default locale).
`scripts/release.sh <version>` fills `@VERSION@`, `@URL@`, `@SHA256@` and `@DATE@` and writes
the result to `dist/<version>/winget/`. Check it with `winget validate dist/<version>/winget`
and try it with `winget install --manifest dist/<version>/winget` (after
`winget settings --enable LocalManifestFiles`).

The package is the release zip with a portable `durablebrowsers.exe`: winget puts it on the
PATH. It does not run `durablebrowsers install`; after `winget install` the person runs
`durablebrowsers install` once for the Start menu, the tray and the logon entry.

## The download URL

The manifests point at the public GitHub release:
`https://github.com/FichtelSystems/durablebrowsers/releases/download/vX.Y.Z/`
(the default of `DURABLEBROWSERS_DOWNLOAD_BASE`; `release.sh --publish` uploads the zip there,
so the checksum in the manifest is that file's). Submitting to `microsoft/winget-pkgs` is not done
yet: it is a pull request there with the three files of `dist/<version>/winget/`, after
`winget validate`.
