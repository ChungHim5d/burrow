<img src="design/icon.svg" width="40" height="40" alt="Burrow icon">

# Burrow

A calm Windows desktop app for [Mole](https://github.com/tw93/Mole), the free command-line tool that checks and cleans your PC.

![Status screen](design/screenshots/status-light.png)

> Unofficial personal project. Not made by or connected with Mole or its author. Burrow runs the `mo` command you install yourself and contains none of Mole's code.

**Status:** in development. Read-only: this version cannot delete anything.

## Screens

| Screen | Shows |
|---|---|
| Status | Health score, processor, memory, drive, network, busiest apps |
| Clean | Preview of what could be cleaned |
| Disk | What fills your drive |
| Apps | Installed apps by size |
| History | Past cleanups |

## Requirements
- Windows 10 or 11
- Mole: `scoop install mole`

## Development
Needs Go, the [Wails v2](https://wails.io) command-line tool, and NSIS for the installer.

```powershell
wails dev                  # run with live reload
go test ./internal/...     # tests
wails build -nsis          # build the installer into build/bin
```

## Project layout
```
design/            Approved design as working code, with screenshots
docs/SPEC.md       What the app does and its safety rules
docs/prompts/      Step-by-step tasks for coding agents
frontend/          App interface
internal/mole/     Runs mo and reads its output
internal/update/   Checks for and installs Mole updates
```
