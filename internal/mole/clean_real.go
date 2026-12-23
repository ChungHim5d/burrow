package mole

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// CleanRealResult is the outcome of one real `mo clean` run. There is no
// timeout and no cancellation: once started, the process is only stopped if
// Windows ends it. ExitCode is Mole's exit status (non-zero means failed or
// partial); Err is set only when the process could not start.
type CleanRealResult struct {
	Output     string // ANSI colour codes removed
	RawOutput  string // exactly what the process printed, stdout and stderr
	ExitCode   int
	Err        error
	StartedAt  time.Time
	FinishedAt time.Time
}

// DefaultCleanWaitDelay is how long CleanReal waits for mo's output pipes to
// close after mo itself has exited. A child process mo left behind can hold
// the pipes open; after this delay the run counts as finished with mo's own
// exit code. It never applies while mo is still running: Wait has no Context
// or deadline, so the timer starts only when the mo process exits, and
// nothing here ever kills or signals mo. If a surviving child keeps the pipes
// open longer than the delay, Burrow accepts mo's exit code as the result
// (the child may keep running; Burrow does not kill it).
const DefaultCleanWaitDelay = 30 * time.Second

// CleanReal runs exactly `mo clean` with no other arguments, no shell, no
// timeout and no cancellation. It is called only by the Clean flow after the
// user confirms a preview. While it runs, KillAll and SetMoPath refuse.
// WaitDelay bounds waiting for output pipes only after mo exited.
// onStart (optional) receives the process id once started; onLine (optional)
// receives each output line as it arrives, ANSI codes removed.
func (c *Client) CleanReal(onStart func(pid int), onLine func(line string)) CleanRealResult {
	res := CleanRealResult{StartedAt: c.now()}

	c.procMu.Lock()
	if c.realActive || c.realProc != nil {
		c.procMu.Unlock()
		res.Err = ErrCleanRunning
		return res
	}
	// Reserve the single real-clean slot before starting so two callers can
	// never both launch mo clean.
	c.realActive = true
	c.procMu.Unlock()
	clearActive := func() {
		c.procMu.Lock()
		c.realActive = false
		c.procMu.Unlock()
	}

	path, err := c.resolve()
	if err != nil {
		clearActive()
		res.Err = err
		return res
	}

	sink := &lineSink{onLine: onLine}
	cmd := exec.Command(path, "clean")
	cmd.Args = []string{path, "clean"}
	cmd.SysProcAttr = hiddenProcAttr()
	env := append(os.Environ(), c.ExtraEnv...)
	// Make sure an inherited MOLE_DRY_RUN=1 cannot turn the real run into a
	// dry run; clean.ps1 also sets this itself (bin/clean.ps1 Main).
	env = append(env, "MOLE_DRY_RUN=0")
	cmd.Env = env
	cmd.Stdout = sink
	cmd.Stderr = sink
	delay := c.CleanWaitDelay
	if delay <= 0 {
		delay = DefaultCleanWaitDelay
	}
	// WaitDelay starts counting only after mo itself has exited (there is no
	// context/deadline), then closes the output pipes; it never stops mo. A
	// child of mo holding the pipes after mo exited does not mark the clean
	// finished while mo is still alive, and after mo exits the run uses mo's
	// own exit code even if the child keeps the pipes open past the delay.
	cmd.WaitDelay = delay

	if err := cmd.Start(); err != nil {
		clearActive()
		res.Err = fmt.Errorf("mole: clean: %w", err)
		res.FinishedAt = c.now()
		return res
	}

	c.procMu.Lock()
	c.realProc = cmd.Process
	c.realActive = false
	if c.procs == nil {
		c.procs = map[*os.Process]struct{}{}
	}
	c.procs[cmd.Process] = struct{}{}
	c.procMu.Unlock()

	if onStart != nil {
		onStart(cmd.Process.Pid)
	}

	waitErr := cmd.Wait()
	sink.flush()

	c.procMu.Lock()
	delete(c.procs, cmd.Process)
	if c.realProc == cmd.Process {
		c.realProc = nil
	}
	c.procMu.Unlock()

	res.FinishedAt = c.now()
	res.RawOutput = sink.raw()
	res.Output = StripANSI(res.RawOutput)
	if waitErr != nil {
		var ee *exec.ExitError
		switch {
		case errors.Is(waitErr, exec.ErrWaitDelay):
			// mo exited; a child still held its output open for WaitDelay.
			// Count the run finished using mo's own exit code.
			if cmd.ProcessState != nil {
				res.ExitCode = cmd.ProcessState.ExitCode()
			}
		case errors.As(waitErr, &ee):
			res.ExitCode = ee.ExitCode()
		default:
			res.Err = fmt.Errorf("mole: clean: %w", waitErr)
		}
	}
	return res
}

// lineSink captures combined stdout/stderr and forwards complete lines.
type lineSink struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	partial []byte
	onLine  func(string)
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf.Write(p)
	s.partial = append(s.partial, p...)
	for {
		idx := bytes.IndexByte(s.partial, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(string(s.partial[:idx]), "\r")
		s.partial = s.partial[idx+1:]
		if s.onLine != nil {
			s.onLine(StripANSI(line))
		}
	}
	return len(p), nil
}

func (s *lineSink) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.partial) > 0 && s.onLine != nil {
		s.onLine(StripANSI(strings.TrimRight(string(s.partial), "\r")))
		s.partial = nil
	}
}

func (s *lineSink) raw() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// CleanRealItem is one result line Mole printed during a real clean, for
// example "Temporary files (3 items, 7.4MB)". Places are only ever what
// Mole's own output lines report.
type CleanRealItem struct {
	Section string
	Name    string
	Count   Opt[int]
	Bytes   Opt[int64]
	Raw     string
}

// CleanRealSummary is parsed from the real clean's console output.
type CleanRealSummary struct {
	Items            []CleanRealItem
	SectionHeaders   []string
	Completed        bool   // "Cleanup complete" heading
	RemovedLineFound bool   // "Removed: <size> | Items: <n>"
	RemovedRaw       string // the Removed line as printed (ANSI stripped)
	RemovedBytes     Opt[int64]
	RemovedItems     Opt[int]
	NothingFound     bool   // Mole's own "no additional space freed" / "no significant space" lines
	Note             string // that sentence as printed
	ToolCacheDone    bool   // "Tool cache cleanup completed."
	FreeSpaceText    string
	ErrorLines       int
}

var (
	realCountedLineRE = regexp.MustCompile(`^(.*?)\s*\((\d[\d.,]*)\s+(items?),\s*(.+?)\)\s*$`)
	realSizedLineRE   = regexp.MustCompile(`^(.*?)\s*\((.+?)\)\s*$`)
)

// ParseCleanReal reads Mole's real clean output. Layout is from Mole 1.48.0
// source: section headers are Start-Section's "➤ <Title>" lines (log.ps1),
// result lines are Write-Success "Name (N items, SIZE)" (file_ops.ps1
// Remove-SafeItems) or "Name (SIZE)" (Remove-MoleItem), and the summary is
// Show-CleanupSummary (bin/clean.ps1): "Cleanup complete", "Removed: SIZE |
// Items: N" or one of Mole's no-space sentences, then "Free space: ...".
func ParseCleanReal(text string) CleanRealSummary {
	var s CleanRealSummary
	text = StripANSI(text)
	section := ""
	inSummary := false
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if dividerRE.MatchString(trimmed) {
			inSummary = true
			continue
		}
		if inSummary {
			switch {
			case trimmed == "Cleanup complete":
				s.Completed = true
			case strings.HasPrefix(trimmed, "Removed:"):
				s.RemovedLineFound = true
				s.RemovedRaw = trimmed
				parseRemovedLine(trimmed, &s)
			case strings.HasPrefix(trimmed, "No significant reclaimable space detected"):
				s.NothingFound = true
				s.Note = trimmed
			case strings.HasPrefix(trimmed, "System was already clean"):
				s.NothingFound = true
				s.Note = trimmed
			case strings.HasPrefix(trimmed, "Tool cache cleanup completed"):
				s.ToolCacheDone = true
				s.Note = trimmed
			case strings.HasPrefix(trimmed, "Free space:"):
				s.FreeSpaceText = strings.TrimSpace(strings.TrimPrefix(trimmed, "Free space:"))
			}
			continue
		}
		if strings.Contains(trimmed, "Cleanup error:") || strings.Contains(trimmed, "Cannot remove files") ||
			strings.Contains(trimmed, "cannot remove files") || strings.HasPrefix(stripIcon(trimmed), "ERROR") {
			s.ErrorLines++
			continue
		}
		indented := line[0] == ' ' || line[0] == '\t'
		if !indented {
			if trimmed == "Clean Your Windows" || strings.HasPrefix(trimmed, "Use --dry-run") ||
				strings.Contains(trimmed, "| Free space:") || strings.HasPrefix(trimmed, "Running with Administrator") {
				continue
			}
			name := stripIcon(trimmed)
			if name == "" {
				continue
			}
			section = name
			s.SectionHeaders = append(s.SectionHeaders, name)
			continue
		}
		msg := stripIcon(trimmed)
		if msg == "" || msg == "Nothing to tidy" {
			continue
		}
		if m := realCountedLineRE.FindStringSubmatch(msg); m != nil {
			item := CleanRealItem{Section: section, Name: strings.TrimSpace(m[1]), Raw: msg}
			if n, err := parseIntLoose(m[2]); err == nil {
				item.Count = Opt[int]{Value: n, OK: true}
			}
			if b, ok := parseByteSize(strings.TrimSpace(m[4])); ok {
				item.Bytes = Opt[int64]{Value: b, OK: true}
			}
			s.Items = append(s.Items, item)
			continue
		}
		if m := realSizedLineRE.FindStringSubmatch(msg); m != nil {
			if b, ok := parseByteSize(strings.TrimSpace(m[2])); ok {
				s.Items = append(s.Items, CleanRealItem{
					Section: section, Name: strings.TrimSpace(m[1]),
					Count: Opt[int]{Value: 1, OK: true},
					Bytes: Opt[int64]{Value: b, OK: true},
					Raw:   msg,
				})
			}
		}
	}
	return s
}

func parseIntLoose(s string) (int, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	n := 0
	if s == "" {
		return 0, errors.New("empty")
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errors.New("not a number")
		}
		n = n*10 + int(r-'0')
	}
	return n, nil
}

func parseRemovedLine(line string, s *CleanRealSummary) {
	rest := strings.TrimSpace(strings.TrimPrefix(line, "Removed:"))
	parts := strings.SplitN(rest, "|", 2)
	space := strings.TrimSpace(parts[0])
	if b, ok := parseByteSize(space); ok {
		s.RemovedBytes = Opt[int64]{Value: b, OK: true}
	}
	if len(parts) == 2 {
		idx := strings.Index(parts[1], "Items:")
		if idx >= 0 {
			num := strings.TrimSpace(parts[1][idx+len("Items:"):])
			if n, err := parseIntLoose(num); err == nil {
				s.RemovedItems = Opt[int]{Value: n, OK: true}
			}
		}
	}
}
