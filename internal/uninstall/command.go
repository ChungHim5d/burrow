package uninstall

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"Burrow/internal/recycle"
)

// CommandContext supplies everything ParseUninstallCommand needs; tests inject
// a sandbox file lookup, environment and Windows directory.
type CommandContext struct {
	Env             func(string) string
	WindowsDir      string
	InstallLocation string
	FileExists      func(path string) bool
	IsFixedPath     func(path string) bool
}

// Command is a parsed executable + argument list. It is never a shell string.
type Command struct {
	Exe  string
	Args []string
}

var (
	steamURLRe = regexp.MustCompile(`(?i)steam://uninstall/(\d+)`)
	steamKeyRe = regexp.MustCompile(`(?i)^Steam App (\d+)$`)
	driveAbsRe = regexp.MustCompile(`^[A-Za-z]:\\`)
	shellOps   = "&|<>;^`\r\n\x00"
)

// Shell interpreters and Windows' built-in command-line tools are never
// launched as an app uninstaller, even when a registry entry names one.
var forbiddenExes = map[string]bool{
	"cmd.exe": true, "powershell.exe": true, "pwsh.exe": true, "wscript.exe": true,
	"cscript.exe": true, "mshta.exe": true, "conhost.exe": true, "bash.exe": true,
	"sh.exe": true, "wsl.exe": true, "explorer.exe": true,
	"rundll32.exe": true, "reg.exe": true, "regsvr32.exe": true, "curl.exe": true,
	"certutil.exe": true, "bitsadmin.exe": true, "wmic.exe": true, "schtasks.exe": true,
	"sc.exe": true, "net.exe": true, "net1.exe": true, "taskkill.exe": true,
	"tasklist.exe": true, "regedit.exe": true, "msbuild.exe": true, "installutil.exe": true,
	"regasm.exe": true, "regsvcs.exe": true, "odbcconf.exe": true, "ieexec.exe": true,
	"hh.exe": true, "forfiles.exe": true,
	"mavinject.exe": true, "ftp.exe": true, "expand.exe": true, "extrac32.exe": true,
	"replace.exe": true, "makecab.exe": true, "esentutl.exe": true, "pcalua.exe": true,
	"syncappvpublishingserver.exe": true, "takeown.exe": true, "icacls.exe": true,
	"rundll.exe": true, "rundll64.exe": true, "msiexec32.exe": true,
}

// longPathName expands 8.3 short names; tests replace it with a fake map.
var longPathName = realLongPathName

// denied reports whether exe (or its 8.3-expanded long form) names a shell or
// built-in Windows tool.
func denied(exe, long string) bool {
	for _, p := range []string{exe, long} {
		if forbiddenExes[strings.ToLower(filepath.Base(p))] {
			return true
		}
	}
	return false
}

// looksShortName reports whether a path component looks like an 8.3 alias
// (a tilde followed by a digit, e.g. RUNDL~1.EXE).
func looksShortName(p string) bool {
	for _, seg := range strings.Split(p, `\`) {
		if i := strings.IndexByte(seg, '~'); i >= 0 && i+1 < len(seg) && seg[i+1] >= '0' && seg[i+1] <= '9' {
			return true
		}
	}
	return false
}

// badPathArg reports whether one argument is a response file (@file) or a
// path-like argument with a ':' that is not a drive colon (an alternate data
// stream such as C:\app\u.exe:evil.exe).
func badPathArg(a string) bool {
	t := strings.TrimSpace(strings.Trim(a, `"'`))
	if strings.HasPrefix(t, "@") {
		return true
	}
	if !strings.ContainsAny(t, `\/`) {
		return false
	}
	for i := 0; i < len(t); i++ {
		if t[i] != ':' {
			continue
		}
		driveColon := i >= 1 && isLetter(t[i-1]) && (i == 1 || !isAlnum(t[i-2])) &&
			i+1 < len(t) && (t[i+1] == '\\' || t[i+1] == '/')
		if !driveColon {
			return true
		}
	}
	return false
}

// badExeColon reports whether a program path has any ':' other than the drive
// colon (an alternate data stream such as u.exe:evil.exe).
func badExeColon(p string) bool {
	return strings.IndexByte(p, ':') != 1 || strings.Contains(p[2:], ":")
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isAlnum(c byte) bool  { return isLetter(c) || (c >= '0' && c <= '9') }

// msiArgRe is the only Windows Installer argument Burrow runs: exactly the
// normal maintenance/uninstall form /I{GUID} or /X{GUID}, with no other
// switches, no glued arguments and no silent flags (/q*, /qb*, /qn+, /qr,
// /passive, /quiet ...).
var msiArgRe = regexp.MustCompile(`^/[IiXx]\{[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\}$`)

// DetectSteam reports whether this entry belongs to Steam and returns the
// canonical steam://uninstall/<id> URL. It matches a key named "Steam App <n>"
// or an UninstallString carrying steam://uninstall/<n>.
func DetectSteam(keyName, uninstallString string) (string, bool) {
	if m := steamURLRe.FindStringSubmatch(uninstallString); m != nil {
		return "steam://uninstall/" + m[1], true
	}
	if m := steamKeyRe.FindStringSubmatch(strings.TrimSpace(keyName)); m != nil {
		return "steam://uninstall/" + m[1], true
	}
	return "", false
}

// LooksSilentArg reports whether one argument asks for a silent/quiet
// uninstall (any case, glued or separate, slash or dash). Burrow does not add
// silent switches and refuses a normal command that already asks for them.
func LooksSilentArg(arg string) bool {
	s := strings.ToLower(strings.TrimSpace(arg))
	if s == "" {
		return false
	}
	cands := []string{s}
	for _, sep := range []string{"}", "=", ",", ";", "/"} {
		if i := strings.LastIndex(s, sep); i >= 0 && i+1 < len(s) {
			cands = append(cands, s[i+1:])
		}
	}
	// A switch glued after a closing brace, e.g. "}/qn".
	for i := 0; i < len(s); i++ {
		if s[i] == '}' && i+1 < len(s) && (s[i+1] == '/' || s[i+1] == '-') {
			cands = append(cands, s[i+1:])
		}
	}
	for _, c := range cands {
		c = strings.TrimLeft(c, "\"'")
		if len(c) >= 2 && c[0] == '-' && c[1] == '-' {
			c = c[2:]
		}
		if strings.HasPrefix(c, "-") || strings.HasPrefix(c, "/") {
			c = c[1:]
		}
		if c == "" {
			continue
		}
		switch {
		case c == "s", c == "silent", c == "verysilent", c == "quiet", c == "q",
			c == "passive", c == "norestart", c == "suppressmsgboxes", c == "qn", c == "qb", c == "qr":
			return true
		case strings.HasPrefix(c, "q"): // /q, /qn, /qn+, /qb-, /qb+, /qr, /quiet...
			return true
		case strings.HasPrefix(c, "silent"), strings.HasPrefix(c, "verysilent"),
			strings.HasPrefix(c, "quiet"), strings.HasPrefix(c, "passive"),
			strings.HasPrefix(c, "norestart"), strings.HasPrefix(c, "suppressmsgboxes"):
			return true
		case strings.HasPrefix(c, "s:"), strings.HasPrefix(c, "s="):
			return true
		}
	}
	return false
}

// isAllowedMsiexec reports whether exe is this Windows' msiexec.exe.
func isAllowedMsiexec(exe string, ctx CommandContext) bool {
	return strings.EqualFold(filepath.Clean(exe), filepath.Clean(msiexecPath(ctx)))
}

// allowedExeRoots lists the folders an uninstaller may live in: the app's own
// registered InstallLocation tree, Program Files / Program Files (x86) /
// ProgramW6432, ProgramData, the user's LOCALAPPDATA (per-user app folders
// including LOCALAPPDATA\Programs) and the Windows Installer folder.
func allowedExeRoots(ctx CommandContext) []string {
	var roots []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		p = strings.ReplaceAll(p, "/", `\`)
		if !driveAbsRe.MatchString(p) {
			return
		}
		clean := filepath.Clean(p)
		if len(clean) <= 3 { // a drive root is never an app folder
			return
		}
		roots = append(roots, clean)
	}
	if il := safeInstallLocation(ctx); il != "" {
		add(il)
	}
	if ctx.Env != nil {
		for _, k := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "ProgramData"} {
			if v, ok := lookupEnv(ctx.Env, k); ok {
				add(v)
			}
		}
		for _, k := range []string{"LOCALAPPDATA", "WindowsDir"} {
			_ = k
		}
		if v, ok := lookupEnv(ctx.Env, "LOCALAPPDATA"); ok {
			add(v)
		}
	}
	win := ctx.WindowsDir
	if win == "" && ctx.Env != nil {
		if v, ok := lookupEnv(ctx.Env, "SystemRoot"); ok {
			win = v
		}
	}
	if win == "" {
		win = `C:\Windows`
	}
	add(filepath.Join(win, "Installer"))
	// Standard folders on the exe's own drive as a fallback when env is empty.
	if ctx.Env == nil {
		// handled by caller-provided env in tests; nothing to add here
	}
	return roots
}

// safeInstallLocation returns the entry's InstallLocation (8.3 names expanded)
// only when it is a real app folder: never inside the Windows folder (System32,
// SysWOW64, WinSxS ...), ProgramData\Microsoft, nor a broad root such as a
// drive root, Program Files, ProgramData, the user profile, APPDATA,
// LOCALAPPDATA or their parents.
func safeInstallLocation(ctx CommandContext) string {
	il := strings.ReplaceAll(strings.TrimSpace(ctx.InstallLocation), "/", `\`)
	if il == "" || !driveAbsRe.MatchString(il) || strings.Contains(il[2:], ":") {
		return ""
	}
	il = filepath.Clean(longPathName(filepath.Clean(il)))
	if len(il) <= 3 || looksShortName(il) {
		return ""
	}
	win := ctx.WindowsDir
	if win == "" && ctx.Env != nil {
		win, _ = lookupEnv(ctx.Env, "SystemRoot")
	}
	if win == "" {
		win = `C:\Windows`
	}
	inside := []string{win, filepath.Join(win, "System32"), filepath.Join(win, "SysWOW64"), filepath.Join(win, "WinSxS")}
	broad := []string{win}
	if ctx.Env != nil {
		if pd, ok := lookupEnv(ctx.Env, "ProgramData"); ok {
			inside = append(inside, filepath.Join(pd, "Microsoft"))
			broad = append(broad, pd)
		}
		for _, k := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "PUBLIC"} {
			if v, ok := lookupEnv(ctx.Env, k); ok {
				v = filepath.Clean(longPathName(filepath.Clean(v)))
				broad = append(broad, v, filepath.Dir(v))
			}
		}
	}
	low := strings.ToLower(il)
	for _, r := range inside {
		r = strings.ToLower(filepath.Clean(r))
		if low == r || strings.HasPrefix(low, strings.TrimRight(r, `\`)+`\`) {
			return ""
		}
	}
	for _, r := range broad {
		if strings.EqualFold(il, filepath.Clean(r)) {
			return ""
		}
	}
	return il
}

func underRoot(path, root string) bool {
	p := strings.ToLower(filepath.Clean(path))
	r := strings.ToLower(strings.TrimRight(filepath.Clean(root), `\`))
	return len(p) > len(r) && strings.HasPrefix(p, r+`\`)
}

func exeLocationAllowed(exe string, ctx CommandContext) bool {
	for _, root := range allowedExeRoots(ctx) {
		if underRoot(exe, root) {
			return true
		}
	}
	return false
}

// ParseUninstallCommand turns the registered NORMAL UninstallString into
// exe + argument list, or returns a plain error when the command is unclear,
// ambiguous, uses shell features, points at a missing/UNC/removable program,
// or names a shell interpreter. Burrow never falls back to
// QuietUninstallString or adds silent switches.
func ParseUninstallCommand(raw string, ctx CommandContext) (Command, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return Command{}, recycle.NewUserError("This app's uninstall command is empty, so Burrow won't run it.")
	}
	if hasShellOps(text) {
		return Command{}, recycle.NewUserError("This app's uninstall command uses shell features, so Burrow won't run it.")
	}
	expanded, err := expandEnv(text, ctx.Env)
	if err != nil {
		return Command{}, recycle.NewUserError("This app's uninstall command uses a Windows setting Burrow can't expand, so it won't run it.")
	}
	expanded = strings.TrimSpace(expanded)
	if hasShellOps(expanded) {
		return Command{}, recycle.NewUserError("This app's uninstall command uses shell features, so Burrow won't run it.")
	}

	var exeRaw, rest string
	if strings.HasPrefix(expanded, `"`) {
		end := strings.Index(expanded[1:], `"`)
		if end < 0 {
			return Command{}, recycle.NewUserError("This app's uninstall command has an unbalanced quote, so Burrow won't run it.")
		}
		exeRaw = expanded[1 : 1+end]
		rest = expanded[2+end:]
		if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
			return Command{}, recycle.NewUserError("This app's uninstall command is unclear, so Burrow won't run it.")
		}
		rest = strings.TrimSpace(rest)
	} else {
		first := expanded
		if i := strings.IndexAny(expanded, " \t"); i >= 0 {
			first = expanded[:i]
		}
		if strings.EqualFold(first, "msiexec.exe") || strings.EqualFold(first, "msiexec") {
			exeRaw = msiexecPath(ctx)
			rest = strings.TrimSpace(expanded[len(first):])
		} else if ctx.FileExists != nil && ctx.FileExists(strings.TrimRight(expanded, " \t")) {
			exeRaw = strings.TrimRight(expanded, " \t")
		} else {
			// An unquoted path with spaces: Windows resolves the longest
			// prefix that is an existing file (like Mole's Split-UninstallCommand
			// resolves an unquoted path to the longest existing prefix).
			found := false
			if driveAbsRe.MatchString(expanded) {
				for i := len(expanded) - 1; i > 2; i-- {
					if expanded[i] != ' ' && expanded[i] != '\t' {
						continue
					}
					candidate := strings.TrimRight(expanded[:i], " \t")
					if ctx.FileExists != nil && ctx.FileExists(candidate) {
						exeRaw = candidate
						rest = strings.TrimSpace(expanded[i+1:])
						found = true
						break
					}
				}
			}
			if !found {
				return Command{}, recycle.NewUserError("Burrow could not find the uninstall program this app lists on a local fixed drive, so it won't run it.")
			}
		}
	}

	exeRaw = strings.TrimSpace(exeRaw)
	if strings.EqualFold(exeRaw, "msiexec.exe") || strings.EqualFold(exeRaw, "msiexec") {
		exeRaw = msiexecPath(ctx)
	}
	if strings.HasPrefix(exeRaw, `\\`) {
		return Command{}, recycle.NewUserError("This app's uninstaller is on a network path, so Burrow won't run it.")
	}
	if exeRaw == "" || !driveAbsRe.MatchString(exeRaw) {
		return Command{}, recycle.NewUserError("This app's uninstall command does not start with an absolute program path, so Burrow won't run it.")
	}
	exe := filepath.Clean(exeRaw)
	// Only the drive colon is allowed: "u.exe:evil.exe" names an alternate
	// data stream.
	if badExeColon(exe) {
		return Command{}, recycle.NewUserError("This app's uninstall command is unclear, so Burrow won't run it.")
	}
	// Expand 8.3 short names so RUNDLL~1.EXE cannot dodge the deny list; a
	// short name that cannot be expanded is refused.
	long := filepath.Clean(longPathName(exe))
	if badExeColon(long) || looksShortName(long) {
		return Command{}, recycle.NewUserError("This app's uninstall command uses a short or unclear program name, so Burrow won't run it.")
	}
	if !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return Command{}, recycle.NewUserError("This app's uninstaller is not an .exe program, so Burrow won't run it.")
	}
	if denied(exe, long) {
		return Command{}, recycle.NewUserError("This app's uninstall command names a shell or Windows tool, so Burrow won't run it.")
	}
	if ctx.WinDir() != "" {
		if rel, rerr := filepath.Rel(strings.ToLower(ctx.WinDir()), strings.ToLower(exe)); rerr == nil && !strings.HasPrefix(rel, "..") {
			base := strings.ToLower(filepath.Base(exe))
			if base == "cmd.exe" || base == "powershell.exe" || base == "pwsh.exe" || base == "wscript.exe" || base == "cscript.exe" || base == "mshta.exe" {
				return Command{}, recycle.NewUserError("This app's uninstall command names a shell or Windows tool, so Burrow won't run it.")
			}
		}
	}

	args, err := tokenizeWindowsArgs(rest)
	if err != nil {
		return Command{}, recycle.NewUserError("This app's uninstall command has an unbalanced quote, so Burrow won't run it.")
	}
	if denied(exe, long) {
		return Command{}, recycle.NewUserError("This app's uninstall command names a shell or Windows tool, so Burrow won't run it.")
	}
	for _, a := range args {
		if badPathArg(a) {
			return Command{}, recycle.NewUserError("This app's uninstall command passes a response file or an unclear path, so Burrow won't run it.")
		}
	}
	isMsi := strings.EqualFold(filepath.Base(exe), "msiexec.exe")
	if isMsi {
		if !isAllowedMsiexec(exe, ctx) {
			return Command{}, recycle.NewUserError("This app's uninstall command names a Windows Installer program outside the Windows folder, so Burrow won't run it.")
		}
		if len(args) != 1 || !msiArgRe.MatchString(args[0]) {
			return Command{}, recycle.NewUserError("This app's uninstall command uses Windows Installer switches Burrow won't run except /I{GUID} or /X{GUID}, so it won't run it.")
		}
	} else {
		for _, a := range args {
			if LooksSilentArg(a) {
				return Command{}, recycle.NewUserError("This app's uninstall command already asks for a silent uninstall, so Burrow won't run it.")
			}
		}
	}
	if ctx.IsFixedPath != nil && !ctx.IsFixedPath(exe) {
		return Command{}, recycle.NewUserError("This app's uninstaller is not on a local fixed drive, so Burrow won't run it.")
	}
	if ctx.FileExists == nil || !ctx.FileExists(exe) {
		return Command{}, recycle.NewUserError("Burrow could not find the uninstall program this app lists, so it won't run it.")
	}
	if !isMsi && (!exeLocationAllowed(exe, ctx) || !exeLocationAllowed(long, ctx)) {
		return Command{}, recycle.NewUserError("This app's uninstaller is not in the app's own folder or a standard program folder, so Burrow won't run it.")
	}
	return Command{Exe: exe, Args: args}, nil
}

// WinDir is a small helper so CommandContext can be built inline in tests.
func (c CommandContext) WinDir() string { return c.WindowsDir }

func msiexecPath(ctx CommandContext) string {
	win := ctx.WindowsDir
	if win == "" && ctx.Env != nil {
		win = ctx.Env("SystemRoot")
	}
	if win == "" {
		win = `C:\Windows`
	}
	return filepath.Join(win, "System32", "msiexec.exe")
}

func hasShellOps(s string) bool {
	return strings.ContainsAny(s, shellOps)
}

func expandEnv(s string, env func(string) string) (string, error) {
	if env == nil {
		env = func(string) string { return "" }
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '%' {
			b.WriteByte(s[i])
			i++
			continue
		}
		j := strings.IndexByte(s[i+1:], '%')
		if j < 0 {
			return "", fmt.Errorf("unclosed %%")
		}
		name := s[i+1 : i+1+j]
		if name == "" {
			return "", fmt.Errorf("empty variable")
		}
		val, ok := lookupEnv(env, name)
		if !ok {
			return "", fmt.Errorf("unknown variable %q", name)
		}
		b.WriteString(val)
		i = i + 1 + j + 1
	}
	return b.String(), nil
}

func lookupEnv(env func(string) string, name string) (string, bool) {
	if v := env(name); v != "" {
		return v, true
	}
	// Case-insensitive fallback: tests may register "SystemRoot" and look up
	// "systemroot" (and Windows env names are case-insensitive).
	if v := env(strings.ToUpper(name)); v != "" {
		return v, true
	}
	if v := env(strings.ToLower(name)); v != "" {
		return v, true
	}
	return "", false
}

// tokenizeWindowsArgs splits an argument string the way Windows' C runtime /
// CommandLineToArgvW does: whitespace separates, backslashes before a quote
// are special, 2n backslashes + quote give n backslashes and toggle quoting,
// 2n+1 give n backslashes + a literal quote. An unbalanced quote is an error
// (Burrow refuses ambiguous commands instead of guessing).
func tokenizeWindowsArgs(s string) ([]string, error) {
	var args []string
	i := 0
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		var b strings.Builder
		inQuote := false
		for i < len(s) {
			c := s[i]
			if (c == ' ' || c == '\t') && !inQuote {
				break
			}
			if c == '\\' {
				n := 0
				for i < len(s) && s[i] == '\\' {
					n++
					i++
				}
				if i < len(s) && s[i] == '"' {
					for k := 0; k < n/2; k++ {
						b.WriteByte('\\')
					}
					if n%2 == 1 {
						b.WriteByte('"')
						i++
					}
					// even: leave the quote for the quote branch to toggle
				} else {
					for k := 0; k < n; k++ {
						b.WriteByte('\\')
					}
				}
				continue
			}
			if c == '"' {
				inQuote = !inQuote
				i++
				continue
			}
			b.WriteByte(c)
			i++
		}
		if inQuote {
			return nil, fmt.Errorf("unbalanced quote")
		}
		args = append(args, b.String())
	}
	return args, nil
}

// QuoteArgs joins args into the lpParameters string ShellExecuteEx expects.
// It is the inverse of tokenizeWindowsArgs: every argument that is empty or
// contains whitespace or a quote is wrapped in quotes; backslashes before a
// quote (and trailing backslashes before the closing quote) are doubled.
func QuoteArgs(args []string) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		parts = append(parts, QuoteArg(a))
	}
	return strings.Join(parts, " ")
}

// QuoteArg quotes one argument for a Windows command line.
func QuoteArg(a string) string {
	if a != "" && !strings.ContainsAny(a, " \t\n\v\"") {
		return a
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(a); i++ {
		c := a[i]
		if c == '\\' {
			slashes++
			continue
		}
		if c == '"' {
			for k := 0; k < slashes*2+1; k++ {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			slashes = 0
			continue
		}
		for k := 0; k < slashes; k++ {
			b.WriteByte('\\')
		}
		slashes = 0
		b.WriteByte(c)
	}
	for k := 0; k < slashes*2; k++ {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}
