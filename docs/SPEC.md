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
| `mo --version` | Multi-line text: `Mole version 1.48.0`, Windows, Architecture, PowerShell, Disk Free, Install |

This table was read from Mole 1.48.0's source, not from a live run. If real output differs, trust the output and update this table.

## Behaviour
- Find `mo.exe` on PATH, then in Scoop's shims folder, then in `%LOCALAPPDATA%\Programs\mole-cli`.
- No console window may appear. Use timeouts and cancellation. Closing the app stops the whole child process tree. Pause Status when minimised.
- Disk analyses `C:\`. Total and free space come from Windows.
- History counts items, not GB, unless real data proves sizes are available.
- Every screen has loading, empty, error and "Mole is not installed" states.

## Version 1 does not delete
Clean and Uninstall buttons are visible but disabled. No code path may delete anything. Deleting is a separate later project.
