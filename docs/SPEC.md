# Burrow specification

Burrow is a Windows desktop app for one person's own PC. It runs Mole's `mo` command and shows the results. It is not a fork of Mole.

## Stack
- Wails v2: Go backend, WebView2 window
- Frontend: the plain HTML, CSS and JavaScript from `design/`. No framework, no TypeScript. Avoid a bundler; if Wails needs one, use the smallest Vite setup.
- NSIS installer, per user, no administrator rights
- Go code in `internal/mole` (commands) and `internal/update` (updates). `main.go`, `app.go` and `wails.json` sit in the root.

## Allowed commands
| Command | Output |
|---|---|
| `mo status --watch --interval=2s` | One JSON object per line: `health_score`, `health_score_msg`, `uptime` (text, e.g. `"19h 12m"`), `cpu.usage`, `cpu.core_count`, `memory.used/total/used_percent`, `disks[]`, `network[].rx_rate_mbs/tx_rate_mbs`, `top_processes[].name/cpu/memory_bytes` (`cpu` is a percentage of one logical processor; Burrow divides it by `cpu.logical_cpu` to match Task Manager and shows Unknown when `logical_cpu` is missing). `top_processes` is null on the first sample; many other fields exist (`collected_at`, `host`, `uptime_seconds`, `batteries`, etc.) |
| `mo analyze --json <path>` | `scan_status` (complete, partial, unavailable), `path`, `entries[]` (name, path, size in bytes, is_dir, scan_status; may also have `last_access`), `large_files[]` (name, path, size only), `total_size`. Also `overview`, `total_files` |
| `mo uninstall --list` | JSON array when piped: name, id, source, version, publisher, path, size (text), size_bytes. Version, publisher and size_bytes can be null |
| `mo history --json --limit 200` | `sessions[]` (command, run_id, started_at, operation_count, `actions` object of integer counts: removed, recycled, uninstalled, skipped, failed, other) and `operations[]` (timestamp, command, run_id, action, path, detail). Sessions have no size field. Also top-level `logs.operations` (log path) and `limit`. Shapes are from Mole 1.48.0 source (`lib/core/history.ps1`); the live run had empty arrays |
| `mo clean --dry-run` | Text with ANSI colour codes. Section heading `<arrow icon> <Section>` (e.g. `Browser caches`), then item lines `  <circle icon> <Name> (<n> item(s), <size> dry)` (batch), `  <circle icon> <Name> (<size> dry)` (single path, count not printed, counts as 1) or `  <circle icon> <Name>` with no count or size (owner caches). Empty sections print `  ✓ Nothing to tidy` (not a result). A printed `0B` means the size could not be measured (Mole suppresses truly measured 0B batch rows); treat it as unknown, not zero. Single-path lines can also be recycled folders, which Mole prints but does not add to `Potential space`, so section sums may exceed it. Sizes are binary units B/KB/MB/GB/TB with 1–2 decimals. Summary block: `Dry run complete - no changes made`, `Potential space: <size> | Items: <n>`, `Free space: ...`, `Detailed file list: <path>`. Also writes `%USERPROFILE%\.config\mole\clean-list.txt`: comment header, blank line, `# <description>` headings, then one path per line |
| `mo clean` (real, 0.2.0) | Only started by the user's click and confirm on a fresh preview (`ConfirmClean`), never by an agent or test on the real PC. No other flags, ever: never `--system`, `--whitelist`, `--game-media`, `--gpu-shaders`. No Cancel and no timeout; closing the window and every process-kill path are blocked while it runs. Real item lines look like `  ✓ <Name> (<n> items, <size>)` or `  ✓ <Name> (<size>)`; summary block: `Cleanup complete`, `Removed: <size> | Items: <n>` (or `No significant reclaimable space detected.` / `System was already clean; no additional space freed.`), `Free space: <size>`. Non-zero exit is a failed/partial result. History files (`clean-list.txt`, `operations.log`) stay in place |
| `mo --version` | Multi-line text: `Mole version 1.48.0`, Windows, Architecture, PowerShell, Disk Free, Install |

This table was read from Mole 1.48.0's source, not from a live run. If real output differs, trust the output and update this table.

## Behaviour
- Find `mo.exe` on PATH, then in Scoop's shims folder, then in `%LOCALAPPDATA%\Programs\mole-cli`.
- No console window may appear. Use timeouts and cancellation. Closing the app stops the whole child process tree. Pause Status when minimised.
- Disk analyses `C:\`. Total and free space come from Windows.
- History counts items, not GB, unless real data proves sizes are available.
- Every screen has loading, empty, error and "Mole is not installed" states.

## Clean (0.2.0)
- `PrepareClean` always runs a fresh `mo clean --dry-run` and returns a preview (id, sections, total, timestamp). The total is Mole's `Potential space`, with "At least" when any size is unknown.
- `ConfirmClean(previewId)` is the only way to start a real clean. The id must be the latest, unexpired (5 minutes) preview from this app instance. A second call while preparing or running is refused. The run is exactly `mo clean`, arguments as a list, no shell, no admin, no Cancel, no timeout.
- Closing the window is blocked while a real clean runs; updating Mole, changing Mole's location, Reset settings and every kill path are refused too. A `%APPDATA%\Burrow\clean-run.json` marker (state, start time, pid) is written before the start and updated on finish; a stale `running` marker with no live process shows "Interrupted" until acknowledged.
- Progress never invents a percentage: elapsed time plus only the places Mole's own output lines report. The result uses Mole's `Removed:` summary when present; otherwise Windows free space before/after is labelled "Windows reports about X more free space", or Unknown.
- Keep (`KeepItem`, `KeepSection`, `ListKept`, `UndoKeep`) writes the item's exact full paths from `clean-list.txt` to `%USERPROFILE%\.config\mole\whitelist.txt`, one per line. Mole trims lines, ignores blank and `#` lines, matches full paths case-insensitively for the path itself and its whole subtree, and treats wildcards (`* ? [`, backtick) as patterns, so Burrow never writes patterns. Sections can be kept only at 20 paths or fewer; items with no path say "Can't be kept here". Before writing: backup in `%APPDATA%\Burrow\backups`, atomic temp+rename, re-read; after writing: a fresh `--dry-run` must no longer list the path, else the backup is restored. Exactly what was added is in `%APPDATA%\Burrow\kept.json`; undo removes only that exact line from the current file.

## Safety for agents and tests
- No agent or test may ever run on this PC: a real `mo clean`, a real uninstaller, a real Recycle Bin move, or an edit to the real `%USERPROFILE%\.config\mole\whitelist.txt`.
- Allowed for real: `mo clean --dry-run`, `mo uninstall --list`, `mo --version`, `mo history`, `mo status`, `mo analyze`.
- Destructive paths are tested only with fakes inside a temp sandbox (`internal/testsandbox`), whose guard aborts on any path outside the sandbox root or equal to/containing the real user profile. A static test checks that non-test code only names the allowed mo argument lists.
