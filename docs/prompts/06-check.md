# Step 6: Final check

You did not write this code. Review the whole project and try to prove it is wrong. Do not run any Mole command that can delete files.

1. Safety: list every place the app starts a process, with file and line. Confirm nothing can delete files, run text from the frontend or ask for administrator rights.
2. Data: compare every screen with raw `mo` output.
3. Failures: Mole missing, offline, broken JSON, null fields, cancelled scan, closing during a scan. Confirm no `mo` process is left running.
4. Design: compare all 5 screens in light and dark with `design/screenshots/`. Check contrast, cut-off text, 960x680, 1440p, and 125% and 150% Windows scaling.
5. Performance: CPU, GPU and memory when idle, on Status and when minimised.
6. Installer: ask me before installing. Then check install, launch and uninstall.
7. GitHub: search all files and the Git history for my username, personal paths, keys and Mole's own code.

Report problems as Critical, Important or Minor, with file, line and how to reproduce. Send Critical and Important ones back to be fixed, then check again. Only say something passes if you ran the check. List what you could not test.
