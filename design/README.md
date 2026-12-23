# Burrow design reference

This is the approved look, as working code. **Reuse it. Do not redesign it or rewrite it from scratch.**
Double-click `index.html` to see it. It needs no build step and no internet.

| File | What it is | What to do with it |
|---|---|---|
| `index.html` | Window frame, menu, update dialog | Copy into the Wails frontend |
| `styles.css` | Colours, type, glass, layout | Copy as is |
| `glass.js` | Liquid glass edge bending | Copy as is |
| `app.js` | Draws the five screens | Copy, then connect it to the backend |
| `sample-data.js` | Fake data in Mole's field names | Replace with real data, then delete |
| `fonts/` | Geist font and its licence | Copy both files |
| `screenshots/` | All 5 screens, light and dark, 1200x860 | Compare your result with these |

## Connecting real data
- `app.js` reads everything from `window.DATA`. Return the same shapes from the Go backend and call `draw()` again after an update.
- `status`, `analyze`, `apps` and `history` use the field names from `mo status --watch`, `mo analyze --json`, `mo uninstall --list` and `mo history --json`. Check them against real output first.
- `recent`, `clean`, `drive`, `actions` and `update` are made by Burrow itself, not by Mole.
- For live Status updates, redraw only that screen, no more than once every 2 seconds.
- Buttons carry `data-do="..."`: scan, open, cancel, retry, clean, uninstall, update, run-update, min, max, quit. Only the dialog's open and close work here.
- The title bar's `.drag` strip already uses Wails' `--wails-draggable: drag`.

## Rules
- Put `class="glass"` on an element, then call `Glass.attach(root)` after drawing it. Never put glass inside glass.
- Glass needs the coloured `.backdrop` behind it. Without it, glass looks plain grey.
- The backdrop moves only when the section changes. Do not add endless animation.
- Always pass names and paths through `esc()`. They come from the PC and are not trusted.
- Show "Unknown" for missing values. Never show 0 or a guess.
- Mole's history has counts, not sizes, so History counts items, not GB.
- Keep `actions.clean` and `actions.uninstall` false until deleting has been built and tested separately.

## Test links
Add to the address: `?section=status|clean|disk|apps|history`, `&theme=light|dark`, `&state=loading|error|missing|empty`
