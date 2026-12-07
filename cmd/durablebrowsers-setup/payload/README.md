The setup's payload. `scripts/release.sh` copies `durablebrowsers.exe` and
`durablebrowsersw.exe` here (git-ignored, as every `.exe`) before it builds
`durablebrowsers-setup.exe`, which embeds this folder, and removes them after.
