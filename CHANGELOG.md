# Changelog

## Unreleased
- Approved design and project structure.
- Wails v2 scaffold; app and window named "Burrow".
- Moved the approved interface into the app in a frameless 1200x860 window (min 960x680) with working min, max, quit and drag, still on sample data.
- Status, Clean, Disk, Apps and History now show live data from Mole (clean previews, Windows drive space with a cancellable scan and drill-down, app search and Open folder, item-count history); sample data removed. Clean and Uninstall stay disabled.
- Fixed Disk layer labels along the wavy borders and thin layers, added "Biggest files" for selected folders, styled the scrollbars, merged repeated Clean detail names with item counts and ticked-section totals, matched Task Manager process percentages, and added an empty-history guard test.
- Apps list frame no longer scrolls its glass rim; Clean counts only ticked places, drops "selected" from its disabled button, and lines up the tick box and size with the title when details are open; more space between Disk "Biggest files" rows; generated Wails bindings are git-ignored.
- Mole update checks (GitHub releases, Windows builds only, at most once a day plus "Check now") and an Update button that runs Scoop, WinGet or "mo update" only after a click, stops Burrow's mo processes first, shows progress, verifies `mo --version` and all JSON commands afterwards, and disables only a screen that no longer matches. Per-user Burrow installer under %LOCALAPPDATA%\Programs\Burrow with its own original icon; uninstalling leaves Mole alone; Burrow's version 0.1.0 shown in the sidebar.
- Uninstaller now removes only the files Burrow installed and deletes its folder only when empty (never recursively); the installer always installs into a `Burrow` subfolder. Release notes are converted to safe plain text (HTML, scripts and styles stripped, entities decoded, Markdown flattened). Apps lists in the background with a 3-minute limit, elapsed progress, a Cancel button, and the last saved list with its scan time while refreshing.
