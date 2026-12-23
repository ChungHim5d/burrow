# Rules for every agent

Read `docs/SPEC.md` before any work, and `design/README.md` before any interface work.

## Safety: never break these
1. In the app, only the user's click and confirm may start `mo clean` (no other flags). No agent or test may ever run on this PC: a real `mo clean`, a real uninstaller, a real Recycle Bin move, or an edit to the real whitelist.txt; use fakes in a sandbox. Allowed for real: `--dry-run`, `--list`, `--version`, history.
2. Never run `mo purge`, `mo installer`, `mo optimize`, `mo remove` or `mo uninstall` on this PC. The one exception is `mo uninstall --list`, which is read-only.
3. The backend has one function per allowed command. The frontend never sends command text or paths.
4. Pass arguments as a list, never as one joined shell string. A real clean runs `mo clean` with nothing else (never `--system`, `--whitelist` or any other flag); it has no Cancel and no timeout.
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
