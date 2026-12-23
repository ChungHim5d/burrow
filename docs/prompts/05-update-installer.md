# Step 5: Updater and installer

## Update check (`internal/update`)
- At most once a day, plus a "Check now" button, call `https://api.github.com/repos/tw93/Mole/releases?per_page=100`
- Mac and Windows releases share this repo. Use only tags matching `^v\d+\.\d+\.\d+-windows$`, ignoring case: both `V1.48.0-windows` and `v1.30.0-windows` exist.
- Compare version parts as numbers with `mo --version`.
- If newer, show the update message and dialog from the design. Show release notes as plain text. Never update silently.
- If offline or rate-limited, do nothing and try later.

## Update button
Choose by where `mo` is installed:
- Scoop (`\scoop\apps\mole\` or a Scoop shim): `scoop update`, then `scoop update mole`
- WinGet package folder: `winget upgrade tw93.MoleCLI`
- Git install (has a `.git` folder): `mo update`
- Anything else: show instructions and run nothing

Stop every `mo` process this app started first. Show progress. If the package manager does not have the new version yet, say so. Afterwards check `mo --version` and all JSON commands. If one no longer matches, disable only that screen and explain why.

## Installer
- `wails build -nsis`: per user, Start Menu shortcut, uninstaller, simple original icon.
- Uninstalling Burrow must not remove Mole or its settings.

Test version logic with fake release data, including Mac-only releases. Commit, give me the installer's full path and stop.
