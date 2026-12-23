# Changelog

## Unreleased
- Approved design and project structure.
- Wails v2 scaffold; app and window named "Burrow".
- Moved the approved interface into the app in a frameless 1200x860 window (min 960x680) with working min, max, quit and drag, still on sample data.
- Status, Clean, Disk, Apps and History now show live data from Mole (clean previews, Windows drive space with a cancellable scan and drill-down, app search and Open folder, item-count history); sample data removed. Clean and Uninstall stay disabled.
- Fixed Disk layer labels along the wavy borders and thin layers, added "Biggest files" for selected folders, styled the scrollbars, merged repeated Clean detail names with item counts and ticked-section totals, matched Task Manager process percentages, and added an empty-history guard test.
- Apps list frame no longer scrolls its glass rim; Clean counts only ticked places, drops "selected" from its disabled button, and lines up the tick box and size with the title when details are open; more space between Disk "Biggest files" rows; generated Wails bindings are git-ignored.
