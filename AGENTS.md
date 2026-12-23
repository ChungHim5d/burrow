# Rules for every agent

Read `docs/SPEC.md` before any work, and `design/README.md` before any interface work.

## Safety: never break these
1. `mo clean` without `--dry-run` deletes files permanently and does NOT ask first. Never run it. Only `mo clean --dry-run` is allowed.
2. Never run `mo purge`, `mo installer`, `mo optimize`, `mo remove` or `mo uninstall` on this PC. The one exception is `mo uninstall --list`, which is read-only.
3. The backend has one function per allowed command. The frontend never sends command text.
4. Pass arguments as a list, never as one joined shell string.
5. Never ask for administrator rights.
6. Ask before installing any software.

## Working
- Do only the step you were given, then stop and report.
- Reuse the code in `design/`. Do not edit, move or delete that folder, and do not redesign anything.
- Never show made-up numbers. If a value is missing, show "Unknown".
- Remove my username and personal paths from test data before saving it.
- Do not copy Mole's code, logo, artwork or wording.
- Run `go vet ./internal/...` and `go test ./internal/...` before each commit.
- Commit small steps with clear messages. Never push unless I ask.
- Add a line to `CHANGELOG.md` when something visible changes.
