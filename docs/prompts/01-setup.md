# Step 1: Set up the project

1. Check for Go, the Wails v2 command-line tool, NSIS, WebView2, Git and `mo`. List what is missing with its install command, and ask before installing. For `mo`, prefer `scoop install mole`.
2. If there is no `.git` folder, run `git init -b main` and commit the existing files as "Add design and project structure".
3. Add the Wails v2 project to this repository's root. If `wails init` needs an empty folder, create it in a temporary subfolder and move the files up. Keep every existing file. Merge the ignore lists. Do not replace `README.md`, `AGENTS.md`, `design/` or `docs/`.
4. Name the app and window "Burrow".
5. Confirm that `wails dev` opens a window. Delete the template's demo code and any temporary folder.
6. Delete `.gitkeep` files from folders that now have content.

Commit. Report what was installed, what works and any problem, then stop.
