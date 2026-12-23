# Step 2: Connect to Mole

Build only the Go backend in `internal/mole`. No interface work.

1. Run each allowed command from `docs/SPEC.md` once. Save the raw output in `internal/mole/testdata/raw/` (ignored by Git), then save cleaned copies in `internal/mole/testdata/` with my username and personal paths replaced.
2. Compare real output with the table in `docs/SPEC.md`. Fix the table if it is wrong and tell me.
3. Write one function per command, following Behaviour in `docs/SPEC.md`.
4. For `mo clean --dry-run`, check that `clean-list.txt` is newer than the start of the run before reading it.
5. Null, missing or unexpected fields must give a clear error or "Unknown", never a crash or a zero.
6. Test with `testdata/`: normal output, null fields, broken JSON, timeout, cancel, and `mo` missing.

Run vet and tests, commit, report the results and stop.
