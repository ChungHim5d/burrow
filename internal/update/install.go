package update

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Kind is how Mole is installed on this PC.
type Kind string

const (
	KindScoop  Kind = "scoop"
	KindWinGet Kind = "winget"
	KindGit    Kind = "git"
	KindOther  Kind = "other"
)

// InstallLine returns the value of the "Install:" line in mo --version text.
func InstallLine(versionText string) string {
	for _, line := range strings.Split(strings.ReplaceAll(versionText, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), "install:") {
			return strings.TrimSpace(line[len("install:"):])
		}
	}
	return ""
}

// DetectKind decides how Mole was installed. isDir reports whether a path is
// a directory (used to look for a .git folder); nil skips that check.
//
// Scoop is identified by the install path (apps\mole or the Scoop shim) or,
// as a second check, by the "Install: Scoop" line of mo --version.
func DetectKind(moPath, versionText string, isDir func(string) bool) Kind {
	p := strings.ToLower(filepath.ToSlash(strings.TrimSpace(moPath)))
	if strings.Contains(p, "/scoop/apps/mole/") ||
		strings.HasSuffix(p, "/scoop/shims/mo.exe") ||
		strings.HasSuffix(p, "/scoop/shims/mo") ||
		strings.EqualFold(InstallLine(versionText), "scoop") {
		return KindScoop
	}
	if strings.Contains(p, "/microsoft/winget/packages/") {
		return KindWinGet
	}
	if isDir != nil && p != "" {
		dir := filepath.Dir(moPath)
		for i := 0; i < 3; i++ {
			if isDir(filepath.Join(dir, ".git")) {
				return KindGit
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return KindOther
}

// Step is one command Burrow runs to update Mole. Args is always a list.
type Step struct {
	Label string
	Exe   string // "scoop", "winget" or "mo"
	Args  []string
}

// Steps returns the exact commands for an install kind. KindOther returns no
// steps: Burrow only shows instructions.
func Steps(kind Kind) []Step {
	switch kind {
	case KindScoop:
		return []Step{
			{Label: "Updating Scoop…", Exe: "scoop", Args: []string{"update"}},
			{Label: "Updating Mole with Scoop…", Exe: "scoop", Args: []string{"update", "mole"}},
		}
	case KindWinGet:
		return []Step{
			{Label: "Updating Mole with WinGet…", Exe: "winget", Args: []string{"upgrade", "tw93.MoleCLI"}},
		}
	case KindGit:
		return []Step{
			{Label: "Updating Mole…", Exe: "mo", Args: []string{"update"}},
		}
	}
	return nil
}

// OtherInstructions is shown for installs Burrow cannot update itself.
const OtherInstructions = "Burrow cannot update this copy of Mole automatically. Update Mole with the tool you installed it with, then reopen Burrow."

// Runner executes one update command. Tests replace it with a fake so no real
// scoop, winget or mo update ever runs.
type Runner interface {
	Run(ctx context.Context, exe string, args []string) (string, error)
}

// Deps is everything Run needs. It is filled by the app; tests use fakes.
type Deps struct {
	Runner      Runner
	Stop        func() // stops every mo process started by this app
	Kind        Kind
	MoPath      string
	VersionText string // mo --version text before the update
	Target      string // newer version from the update check
	Version     func(ctx context.Context) (string, error)
	Checks      func(ctx context.Context) map[string]error
	OnProgress  func(message string)
}

// Result describes what Run did.
type Result struct {
	Kind            Kind
	Ran             bool
	Target          string
	InstalledBefore string
	InstalledAfter  string
	UpToDate        bool
	StepsRun        []string
	Message         string
	Disabled        map[string]string
	Err             error
}

var screenNames = map[string]string{
	"status":  "Status",
	"clean":   "Clean",
	"disk":    "Disk",
	"apps":    "Apps",
	"history": "History",
}

func managerName(k Kind) string {
	switch k {
	case KindScoop:
		return "Scoop"
	case KindWinGet:
		return "WinGet"
	case KindGit:
		return "Mole's own updater"
	}
	return "Your installer"
}

// Run updates Mole with the commands for deps.Kind. It is only called after
// the user clicks Update in the dialog. It stops this app's mo processes
// first, runs each command, then checks mo --version and every JSON command.
// Screens whose command no longer matches are returned in Disabled; nothing
// is done for KindOther.
func Run(ctx context.Context, deps Deps) Result {
	res := Result{Kind: deps.Kind, Target: deps.Target, Disabled: map[string]string{}}
	if v, ok := ParseInstalled(deps.VersionText); ok {
		res.InstalledBefore = v.String()
	}
	progress := func(msg string) {
		if deps.OnProgress != nil {
			deps.OnProgress(msg)
		}
	}

	if deps.Kind == KindOther {
		res.Message = OtherInstructions
		return res
	}

	progress("Stopping Mole processes started by Burrow…")
	if deps.Stop != nil {
		deps.Stop()
	}

	steps := Steps(deps.Kind)
	var stepErr error
	for _, step := range steps {
		if ctx.Err() != nil {
			stepErr = ctx.Err()
			break
		}
		progress(step.Label)
		if deps.Runner == nil {
			stepErr = errors.New("update: no command runner")
			break
		}
		res.Ran = true
		res.StepsRun = append(res.StepsRun, step.Label)
		out, err := deps.Runner.Run(ctx, step.Exe, step.Args)
		if err != nil {
			msg := strings.TrimSpace(out)
			if msg == "" {
				msg = err.Error()
			}
			stepErr = fmt.Errorf("%s failed: %s", step.Label, strings.TrimSuffix(msg, "."))
			break
		}
	}
	if stepErr != nil {
		res.Err = stepErr
	}

	progress("Checking Mole after the update…")
	var afterText string
	if deps.Version != nil {
		text, err := deps.Version(ctx)
		if err != nil {
			if res.Err == nil {
				res.Err = fmt.Errorf("Mole's version could not be read: %w", err)
			}
		} else {
			afterText = text
			if v, ok := ParseInstalled(text); ok {
				res.InstalledAfter = v.String()
			}
		}
	}
	if deps.Checks != nil && ctx.Err() == nil {
		for screen, err := range deps.Checks(ctx) {
			if err == nil {
				continue
			}
			name := screenNames[screen]
			if name == "" {
				name = screen
			}
			res.Disabled[screen] = fmt.Sprintf("%s is disabled because Mole's output changed after the update: %s", name, err.Error())
		}
	}

	switch {
	case res.Err != nil:
		res.Message = "The update did not finish: " + res.Err.Error() + "."
	case res.Target != "" && res.InstalledAfter == "":
		res.Message = "Mole was updated, but its version could not be read."
	case res.Target != "":
		target, okT := ParseTag("v" + res.Target + "-windows")
		after, okA := ParseInstalled(afterText)
		if okT && okA && after.Compare(target) >= 0 {
			res.UpToDate = true
			res.Message = fmt.Sprintf("Mole is now %s.", after.String())
		} else if okT {
			res.Message = fmt.Sprintf("%s does not have Mole %s yet. You still have %s.", managerName(deps.Kind), target.String(), res.InstalledAfter)
		}
	default:
		res.Message = "Mole was updated."
	}
	return res
}

// ExecRunner runs the real commands with arguments passed as a list. It is
// never used by tests.
type ExecRunner struct {
	MoPath   string
	LookPath func(string) (string, error)
}

// Run executes one step and returns its combined output.
func (r ExecRunner) Run(ctx context.Context, exe string, args []string) (string, error) {
	look := r.LookPath
	if look == nil {
		look = execLookPath
	}
	var path string
	var err error
	switch exe {
	case "mo":
		path = r.MoPath
		if path == "" {
			path, err = look("mo.exe")
		}
	default:
		path, err = look(exe)
	}
	if err != nil {
		return "", fmt.Errorf("%s was not found: %w", exe, err)
	}
	return runHidden(ctx, path, args)
}
