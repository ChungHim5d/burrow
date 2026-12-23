<img src="design/icon.svg" width="40" height="40" alt="Burrow icon">

# Burrow

A calm Windows desktop front-end for [Mole](https://github.com/tw93/Mole), the command-line PC cleanup tool. It previews and runs Clean after you confirm, opens each app's own uninstaller, moves chosen leftovers and old setup files to the Recycle Bin, and reads Mole's protected list with backup and Undo for lines Burrow adds.

![Platform](https://img.shields.io/badge/platform-Windows-0078D6)
![Version](https://img.shields.io/badge/version-0.2.0-blue)
![Built with](https://img.shields.io/badge/built%20with-Go%20%2B%20Wails%20v2-00ADD8)

> **Real actions need your click.** Burrow previews `mo clean --dry-run` first; a real `mo clean` (no extra flags), an app's own uninstaller, or a move to the Recycle Bin only starts after you confirm. Nothing is removed without asking. While the window is open Burrow does read-only work on its own: `mo status --watch` for the Status page (paused when minimised) and, if left on in Settings, a once-a-day check for a Mole update (it never installs one without your click). See [Safety model](#safety-model).
>
> **Unofficial.** Burrow is not affiliated with or endorsed by Mole or its author. It contains none of Mole's code, logo or artwork; it drives the `mo.exe` you install yourself.

## Features

| Screen | What it does |
|---|---|
| **Status** | Live health score, CPU, memory, disks, network and busiest processes from `mo status --watch`. Pauses while minimised. Lists other mounted drives. |
| **Disk** | Drive picker and folder scan via `mo analyze --json`, drill-down into folders, **Layers / Largest files** (the 20 largest files from the scan, with **Show in folder** only — no delete; Windows system files are labelled "Used by Windows"), per-drive saved results with scan time, and a notice when Mole reports a partial scan. Removable and network drives are never scanned automatically. |
| **Largest files** | On the Disk screen, a **Largest files** tab lists the 20 largest files from the scan (largest first), labels Windows page/hibernation files "Used by Windows", and offers **Show in folder** only — never a delete button. "Big doesn't mean safe to delete." |
| **Apps** | Installed apps from `mo uninstall --list`, with search, details, **Open folder**, and each app's real icon (read from Windows icon data, cached as PNG, with a letter-tile fallback). Uninstall opens the app's own uninstaller, then offers leftovers after the registry says it is gone; each leftover is unticked until you choose it and moves to the Recycle Bin. Install folders that may hold your own files are not offered. |
| **Clean** | Fresh `mo clean --dry-run` preview (Mole's own list of places, not whole drives), confirm dialog ("Deleted for good, not sent to the Recycle Bin."), then a real `mo clean` with no flags, no Cancel and no timeout; honest elapsed/places progress and result. **Keep this** adds full paths from `clean-list.txt` to Mole's protected list (`whitelist.txt`) with a backup and Undo, verified by a fresh dry run. Old setup files tab (`.msi` directly in Downloads, 14+ days old): unticked by default, moved to the Recycle Bin after confirm; a move Burrow cannot confirm is reported as **Not confirmed**, never as moved. |
| **History** | Past cleanup sessions from `mo history --json`, counted in items (Mole's history stores no sizes). |
| **Settings** | Theme (system, light, dark), glass effect, start page (including last page used), default drive, daily Mole update check, Mole location and install type, **Protected places** (live list from Mole's file: lines Burrow added can be Undone; the file's own lines are shown as "In the file" read-only; existing file lines are never edited or removed), log folder, reset, about. |
| **Update notice** | Checks GitHub for a newer Windows build of Mole and shows release notes as plain text. Updating runs only when you click **Update** (Scoop, WinGet or `mo update`); nothing updates silently. |

Burrow is Windows-only, unofficial (not affiliated with or endorsed by Mole or its author), and the installer is unsigned, so SmartScreen may warn.

## Screenshots

The screenshots below are from the approved design in [`design/`](design/README.md) and show **made-up sample data**, not data from a real PC.

| Screen | Light | Dark |
|---|---|---|
| Status | [status-light.png](design/screenshots/status-light.png) | [status-dark.png](design/screenshots/status-dark.png) |
| Disk | [disk-light.png](design/screenshots/disk-light.png) | [disk-dark.png](design/screenshots/disk-dark.png) |
| Apps | [apps-light.png](design/screenshots/apps-light.png) | [apps-dark.png](design/screenshots/apps-dark.png) |
| Clean | [clean-light.png](design/screenshots/clean-light.png) | [clean-dark.png](design/screenshots/clean-dark.png) |
| History | [history-light.png](design/screenshots/history-light.png) | [history-dark.png](design/screenshots/history-dark.png) |

<img src="design/screenshots/status-light.png" width="420" alt="Status screen, light theme"> <img src="design/screenshots/status-dark.png" width="420" alt="Status screen, dark theme">

## Safety model

- The backend exposes one Go function per allowed `mo` command (`internal/mole`). The frontend calls named functions and never sends command text or arbitrary paths.
- Arguments are passed as a list, never as a joined shell string; `mo.exe` runs hidden with per-command timeouts and its whole process tree is killed on cancel and on exit.
- Read-only and dry-run commands wrapped: `mo status --watch --interval=2s`, `mo analyze --json <path>`, `mo uninstall --list` (and `--rescan`), `mo history --json --limit 200`, `mo clean --dry-run`, `mo --version`.
- A real `mo clean` runs exactly `mo clean` with no other flags (never `--system` or `--whitelist`), only after your click and confirm on an unexpired preview whose protected list has not changed since. It has no cancel or timeout, closing the window is blocked while it runs, and a marker shows "Interrupted" if Burrow was ended mid-run.
- **Keep this** writes full paths only (never patterns) to Mole's `whitelist.txt` with a backup in `%APPDATA%\Burrow\backups` and an Undo for the exact line Burrow added; a fresh dry run checks the path is no longer listed, otherwise the backup is restored. Protected places in Settings are editable only for lines Burrow added; lines already in the file are read-only. Any whitelist change invalidates the preview.
- Burrow never runs `mo purge`, `mo optimize`, `mo remove`, `mo installer` or an interactive `mo uninstall`; uninstalling starts the app's own registered uninstaller, and leftover folders/setup files move only to the Recycle Bin via Windows, never permanently. A move Windows cannot confirm is listed as **Not confirmed**, never as moved. Leftover folders that may hold your own files (saves, savegames, roms, projects, documents, virtual disks) are not offered and the reason is shown.
- No administrator rights are requested. Burrow installs per user into `%LOCALAPPDATA%\Programs\Burrow`.
- The uninstaller removes only the files Burrow installed, its own Start Menu shortcut and its icon cache (PNG files only), and removes the install folder only when it is empty. Mole and its settings are never touched.
- Mole is updated only after the user clicks **Update**; the check itself never changes anything.

## Requirements

- Windows 10 or 11.
- WebView2 runtime. The installer runs Microsoft's WebView2 bootstrapper if it is missing.
- Mole installed, e.g. `scoop install mole`. Burrow looks for `mo.exe` on PATH, then in Scoop's shims folder, then in `%LOCALAPPDATA%\Programs\mole-cli`; you can also pick `mo.exe` in Settings.
- Targeted at Mole 1.48.0 (command output shapes are checked against it).

## Install

1. Download `Burrow-amd64-installer.exe` from the [Releases page](../../releases).
2. Run it. It installs per user into `%LOCALAPPDATA%\Programs\Burrow` with no administrator prompt.
3. The installer is not code-signed, so Windows SmartScreen may warn you before it runs.

## Build from source

Prerequisites:

- Go 1.26 (`go.mod` declares `go 1.26.0`)
- [Wails v2](https://wails.io) CLI (matching the Wails v2.17.4 library in `go.mod`)
- NSIS, for the installer
- Node.js and npm (the frontend is built with Vite 7)
- WebView2 runtime and Mole (`scoop install mole`)

```powershell
wails dev                  # run with live reload
wails build                # build build/bin/Burrow.exe
wails build -nsis          # build the per-user installer into build/bin
go vet ./internal/...      # required before each commit
go test ./internal/...     # required before each commit
```

## Project structure

```
main.go, app*.go         Wails entry point and bound backend methods
wails.json               Wails project config (name, version 0.2.0, frontend scripts)
internal/mole/           Locates mo.exe, runs allowed commands, parses output; real `mo clean` runner
internal/appview/        Screen state: status, disk hub, apps session, clean, history, largest files
internal/clean/          Clean flow: fresh preview, confirm, run marker, progress/result, Keep/Undo
internal/whitelist/      Mole's protected list: encoding-preserving edits, backups, kept.json, Undo
internal/uninstall/      Uninstall flow: registry re-read, own uninstaller launch, leftovers scan/move
internal/recycle/        Recycle Bin seam (IFileOperation) with snapshots, bin checks and Unconfirmed outcome
internal/setupfiles/     Old .msi setup files in Downloads: read-only scan and Recycle Bin move
internal/audit/          Test-time static scanner for permanent-delete/move/shell calls
internal/update/         GitHub release check and Mole update steps
internal/icons/          Read-only Windows icon lookup and PNG cache
internal/settings/       Settings load, save, defaults and reset
internal/testsandbox/    Test-only sandbox guard, fake mo and registry/Recycle fakes
frontend/public/         Plain HTML, CSS and JavaScript interface
frontend/index.html      Frontend entry page
build/windows/installer/ NSIS installer and uninstaller scripts
scripts/                 Icon generator and sandboxed uninstaller test
design/                  Approved design reference, icon and screenshots
docs/                    Specification and step-by-step agent prompts
AGENTS.md                Safety and contribution rules
```

## Architecture

Burrow is a Wails v2 application: a Go backend (`main.go`, `app*.go`, `internal/`) compiled together with the frontend into one `Burrow.exe` that opens a frameless WebView2 window.

- `internal/mole` is the only code that starts `mo.exe`: one method per allowed command, arguments as a list, hidden process, timeouts and process-tree cleanup.
- `internal/appview` turns Mole's output into screen state: a status watcher that stops while minimised, a disk hub with per-drive caching, a background Apps session, Clean preview parsing and History.
- `internal/update` checks GitHub releases (cached, at most once a day unless "Check now") and runs the update steps for Scoop, WinGet or `mo update`.
- `internal/icons` reads Windows icon data and caches PNGs; `internal/settings` loads and saves settings field by field.
- The frontend in `frontend/public` is plain HTML, CSS and JavaScript with no framework (Vite is used only to build it), calling the backend through generated Wails bindings.

## Data and privacy

| Path | Contains |
|---|---|
| `%APPDATA%\Burrow\settings.json` | Your settings (theme, glass, start page, default drive, update check, Mole location) |
| `%APPDATA%\Burrow\apps-cache.json` | Last app list and its scan time |
| `%APPDATA%\Burrow\disk-cache.json` | Last disk scan results per drive |
| `%APPDATA%\Burrow\logs` | Log folder that Settings can open (console errors are written to a file only when `BURROW_LOG_FILE` is set) |
| `%LOCALAPPDATA%\Burrow\icons` | Cached icon PNGs |
| `%LOCALAPPDATA%\Burrow\update-check.json` | Last update-check result and time |

Mole keeps its own files (for example `%USERPROFILE%\.config\mole\`) as part of normal `mo` operation.

- The only network request Burrow makes itself is to the GitHub releases API (`https://api.github.com/repos/tw93/Mole/releases`) for the Mole update check, at most once a day. You can turn automatic checks off in Settings; **Check now** still works. Running a Mole update uses Scoop, WinGet or `mo update`, which use the network themselves.
- No telemetry, analytics or error reporting.

## Known limitations

- Windows only.
- Requires Mole; screens show a "Mole is not installed" state when `mo.exe` cannot be found.
- Disk results can be partial when Mole reports a partial scan; Burrow shows a notice instead of guessing.
- History shows item counts, not sizes, because Mole's history has no size data.
- The installer is unsigned, so SmartScreen may warn.

## Contributing

Read [`AGENTS.md`](AGENTS.md) before changing anything, especially the `mo` command safety rules. In short:

- Make small commits with clear messages, and never push unless asked.
- Run `go vet ./internal/...` and `go test ./internal/...` before each commit.
- Add a line to [`CHANGELOG.md`](CHANGELOG.md) when something visible changes.
- Show "Unknown" for missing values; never invent numbers or copy Mole's code, logo, artwork or wording.

See [`docs/SPEC.md`](docs/SPEC.md) for the specification and [`docs/prompts/README.md`](docs/prompts/README.md) for the step-by-step task list.

## License

License: not yet specified.

## Acknowledgements

- [Mole](https://github.com/tw93/Mole) by tw93 is the engine: all scanning, analysis and cleanup is done by `mo`. Burrow only presents its output.
- Burrow's "Peek" icon is original artwork from `design/icon.svg`, generated into its platform formats by `scripts/make_icon.py`.
