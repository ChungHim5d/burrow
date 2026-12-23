// Package uninstall runs Burrow's uninstall flow: it re-reads the app's own
// registry entry, launches the registered uninstaller through Windows' own
// ShellExecuteEx (so a UAC prompt, if the vendor's manifest asks for one, is
// shown by Windows, never by Burrow), tracks the registry as the source of
// truth, and offers leftovers only after the registry says the app is gone.
//
// Nothing here runs cmd.exe, PowerShell, QuietUninstallString or silent
// switches added by Burrow; the frontend sends app ids only.
package uninstall

import (
	"errors"
	"time"
)

// Status strings in StateView.
const (
	StatusIdle               = "idle"
	StatusWaiting            = "waiting"
	StatusChecking           = "checking"
	StatusGone               = "gone"
	StatusStillPresent       = "still-present"
	StatusCancelled          = "cancelled"
	StatusFailed             = "failed"
	StatusNeedsAdminDeclined = "needs-admin-declined"
	StatusRestartNeeded      = "restart-needed"
	StatusInterrupted        = "interrupted"
	StatusOpenedStore        = "opened-store"
)

// Kind strings: how the app is removed.
const (
	KindRegistry = "registry"
	KindSteam    = "steam"
	KindStore    = "store"
)

// Exit codes that are hints only; the registry decides.
const (
	ExitDeclined = 1223 // UAC prompt declined or ShellExecute cancelled
	ExitCancel   = 1602 // user cancelled the uninstaller
	ExitRestart  = 3010 // restart required
	ExitRestart2 = 1641 // restart initiated
)

// StateView is everything the Uninstall screen polls.
type StateView struct {
	Status           string `json:"status"`
	AppID            string `json:"appId"`
	Name             string `json:"name"`
	Kind             string `json:"kind"` // registry | steam | store
	Message          string `json:"message"`
	Hint             string `json:"hint,omitempty"` // declined | cancelled | restart-needed | failed
	ExitCode         *int   `json:"exitCode"`
	RegistryGone     bool   `json:"registryGone"`
	CanScanLeftovers bool   `json:"canScanLeftovers"`
	CanCheckAgain    bool   `json:"canCheckAgain"`
	StartedAt        int64  `json:"startedAt"` // ms since epoch
	UpdatedAt        int64  `json:"updatedAt"` // ms since epoch
	Active           bool   `json:"active"`
}

// ListedApp is the app as it appeared in Burrow's last mo uninstall --list.
type ListedApp struct {
	ID        string
	Name      string
	Version   string
	Publisher string
	Path      string
	Source    string
}

// SelfInfo identifies Burrow itself so it is never uninstalled from here.
type SelfInfo struct {
	ExePath    string
	OwnFolders []string
}

// Registry is the read-only registry seam (no write methods exist here).
type Registry interface {
	GetString(key, name string) (string, bool, error)
	KeyExists(key string) (bool, error)
	SubKeys(key string) ([]string, error)
}

// Process is one launched uninstaller.
type Process interface {
	Pid() int
	Wait() (exitCode int, err error)
}

// Launcher starts programs/URLs through Windows' shell. The real one uses
// ShellExecuteEx with the default "open" verb; Burrow never elevates itself.
type Launcher interface {
	LaunchExe(exe string, args []string) (Process, error)
	OpenURL(url string) error
}

// ErrAdminDeclined is returned by a Launcher when Windows reports the user
// declined the admin (UAC) prompt (ShellExecuteEx error 1223).
var ErrAdminDeclined = errors.New("admin prompt declined")

// DefaultPollWindow is how long Burrow keeps checking the registry after the
// uninstaller exits before reporting "still present".
const DefaultPollWindow = 2 * time.Minute

// DefaultPollInterval is how often the registry is checked while waiting.
const DefaultPollInterval = 500 * time.Millisecond

// Clock is the injectable time source. Tests advance a fake clock instead of
// sleeping for two minutes.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }
