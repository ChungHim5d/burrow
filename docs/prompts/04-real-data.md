# Step 4: Show real data

Connect `frontend/` to `internal/mole`, then delete `frontend/sample-data.js`. Do not change the look.

- Status: live, with short graphs kept in memory.
- Disk: scan `C:\` with progress and Cancel. Click a layer to see inside, with a way back. Keep the last result and show when it was scanned. Mark partial results.
- Apps: search, details, Open folder. "Unknown" when a size is missing.
- History: count items unless the data really has sizes.
- Clean: preview only, showing categories, sizes and files.
- Clean and Uninstall buttons stay disabled. No code path may delete anything.
- Use the loading, empty, error and missing states already in `app.js`.

Compare each screen's numbers with raw `mo` output and show me a table. Run tests, commit, report and stop.
