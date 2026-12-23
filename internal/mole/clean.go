package mole

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// CleanResult is the preview from mo clean --dry-run. Mole stays in dry-run
// mode; this package never runs a cleaning command without --dry-run.
type CleanResult struct {
	// Text is Mole's console output with ANSI colour codes removed.
	Text string
	// RawText is Mole's console output exactly as printed.
	RawText string
	// ListPath is where clean-list.txt was read from.
	ListPath string
	// ListModTime is clean-list.txt's modification time.
	ListModTime time.Time
	// RunStarted is when the dry run began; the list must be modified after it.
	RunStarted time.Time
	// Categories groups the paths in clean-list.txt.
	Categories []CleanCategory
	// Items is every path listed in clean-list.txt, across all categories.
	Items []string
	// Sections are the dry-run output grouped by Mole's section headings
	// (for example "Browser caches"), with repeated lines summed.
	Sections []CleanSection
	// PotentialSpace and ItemCount come from the summary line, when present.
	PotentialSpace Opt[string]
	// PotentialBytes is PotentialSpace converted to bytes; Unknown if absent
	// or unreadable.
	PotentialBytes Opt[int64]
	ItemCount      Opt[int]
}

// CleanCategory is a titled group of paths in clean-list.txt.
type CleanCategory struct {
	Title string
	Paths []string
}

// CleanSection is one heading from the dry-run text, such as "Browser caches".
// ItemCount and Bytes are the sums of its lines. If any line's count or size
// is Unknown (including a printed "0B", which Mole prints when Get-PathSize
// fails), the section total is Unknown too; UnknownCounts/UnknownBytes say how
// many lines were Unknown. A total is never silently 0.
//
// Single-path lines ("Name (SIZE dry)") can also be recycled folders, which
// Mole prints but excludes from Potential space (file_ops.ps1), so a section
// sum may exceed Potential space.
type CleanSection struct {
	Name          string
	Lines         []CleanLine
	ItemCount     Opt[int]
	Bytes         Opt[int64]
	UnknownCounts int
	UnknownBytes  int
}

// CleanLine is one dry-run result line, such as
// "Example Cache (1 item, 55.3MB dry)". Count and Bytes are Unknown when the
// line does not state them, states them in a form that cannot be read, or
// prints 0B (Mole prints 0B when a size could not be measured).
type CleanLine struct {
	Name      string
	ItemCount Opt[int]
	Bytes     Opt[int64]
	Raw       string
}

var (
	ansiRE = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	// "Name (303 items, 7.4MB dry)" or "Name (1 item, 749KB dry)".
	countedLineRE = regexp.MustCompile(`^(.*?)\s*\((\d[\d.,]*)\s+(items?),\s*(.+?)\s+dry\)\s*$`)
	// "Name (302.3MB dry)" from Remove-MoleItem: one path, count not printed.
	sizedLineRE = regexp.MustCompile(`^(.*?)\s*\((.+?)\s+dry\)\s*$`)
	sizeRE      = regexp.MustCompile(`^([0-9][0-9.,]*)\s*(B|KB|MB|GB|TB)$`)
	dividerRE   = regexp.MustCompile(`^={5,}$`)
)

// StripANSI removes terminal colour escape sequences.
func StripANSI(s string) string {
	return ansiRE.ReplaceAllString(s, "")
}

// CleanListPath returns Mole's default clean-list.txt path.
func CleanListPath() (string, error) {
	home, err := userHomeDir()
	if err != nil || home == "" {
		return "", fmt.Errorf("mole: clean: cannot find user profile folder: %v", err)
	}
	return filepath.Join(home, ".config", "mole", "clean-list.txt"), nil
}

// CleanDryRun runs mo clean --dry-run only, verifies clean-list.txt was
// written by this run, then reads it. Any other clean command is impossible
// through this package.
func (c *Client) CleanDryRun(ctx context.Context) (CleanResult, error) {
	listPath := c.CleanListPath
	if listPath == "" {
		p, err := CleanListPath()
		if err != nil {
			return CleanResult{}, err
		}
		listPath = p
	}
	start := c.now()
	// MOLE_DRY_RUN=1 makes Mole's own dry-run check explicit as well as the flag.
	out, err := c.runEnv(ctx, "clean", DefaultCleanTimeout, []string{"MOLE_DRY_RUN=1"}, "clean", "--dry-run")
	if err != nil {
		return CleanResult{}, err
	}
	info, err := os.Stat(listPath)
	if err != nil {
		return CleanResult{}, fmt.Errorf("mole: clean: clean-list.txt not found at %s: %w", listPath, err)
	}
	if !info.ModTime().After(start) {
		return CleanResult{}, fmt.Errorf("mole: clean: clean-list.txt is stale (modified %s, run started %s); refusing to read an older list",
			info.ModTime().Format(time.RFC3339Nano), start.Format(time.RFC3339Nano))
	}
	data, err := os.ReadFile(listPath)
	if err != nil {
		return CleanResult{}, fmt.Errorf("mole: clean: cannot read clean-list.txt: %w", err)
	}
	cats, items := ParseCleanList(string(data))
	text := StripANSI(string(out))
	res := CleanResult{
		Text:        text,
		RawText:     string(out),
		ListPath:    listPath,
		ListModTime: info.ModTime(),
		RunStarted:  start,
		Categories:  cats,
		Items:       items,
		Sections:    ParseCleanSections(text),
	}
	parseCleanSummary(text, &res)
	return res, nil
}

// ParseCleanList splits clean-list.txt into categories and paths. Header
// comments at the top are ignored, as are blank lines.
func ParseCleanList(data string) ([]CleanCategory, []string) {
	var cats []CleanCategory
	var items []string
	inHeader := true
	var cur *CleanCategory
	for _, raw := range strings.Split(data, "\n") {
		line := strings.TrimSpace(strings.TrimRight(raw, "\r"))
		if inHeader {
			if line == "" {
				inHeader = false
				continue
			}
			if strings.HasPrefix(line, "#") {
				continue
			}
			inHeader = false
		}
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			title := strings.TrimSpace(strings.TrimLeft(line, "#"))
			if title == "" {
				cur = nil
				continue
			}
			cats = append(cats, CleanCategory{Title: title})
			cur = &cats[len(cats)-1]
			continue
		}
		if cur == nil {
			cats = append(cats, CleanCategory{Title: Unknown})
			cur = &cats[len(cats)-1]
		}
		cur.Paths = append(cur.Paths, line)
		items = append(items, line)
	}
	return cats, items
}

// ParseCleanSections reads Mole's dry-run text into sections. ANSI colour
// codes are removed first. Mole's layout (clean.ps1, lib/core/log.ps1,
// lib/core/file_ops.ps1):
//
//	<arrow icon> Browser caches
//	  <circle icon> Brave Cache (1 item, 55.3MB dry)
//	  <circle icon> Cache name
//
// A line without a size (owner caches) or with 0B leaves Bytes Unknown.
// Parsing stops at the summary divider line.
func ParseCleanSections(text string) []CleanSection {
	text = StripANSI(text)
	var sections []CleanSection
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if dividerRE.MatchString(trimmed) {
			break
		}
		indented := line[0] == ' ' || line[0] == '\t'
		if !indented {
			// Preamble lines printed before the first section.
			if trimmed == "Clean Your Windows" ||
				strings.HasPrefix(trimmed, "Dry Run Mode") ||
				strings.Contains(trimmed, "| Free space:") ||
				strings.HasPrefix(trimmed, "Free space:") {
				continue
			}
			if len(sections) == 0 && strings.HasPrefix(trimmed, "Detailed file list:") {
				continue
			}
			name := stripIcon(trimmed)
			if name == "" {
				continue
			}
			sections = append(sections, CleanSection{Name: name})
			continue
		}
		if len(sections) == 0 {
			continue
		}
		msg := stripIcon(trimmed)
		if msg == "" {
			continue
		}
		// Stop-Section prints "Nothing to tidy" (log.ps1); it is not a result.
		if msg == "Nothing to tidy" {
			continue
		}
		sec := &sections[len(sections)-1]
		sec.Lines = append(sec.Lines, parseCleanLine(msg, trimmed))
	}
	for i := range sections {
		totalItems, totalBytes := 0, int64(0)
		itemsOK, bytesOK := true, true
		for _, ln := range sections[i].Lines {
			if ln.ItemCount.OK {
				totalItems += ln.ItemCount.Value
			} else {
				itemsOK = false
				sections[i].UnknownCounts++
			}
			if ln.Bytes.OK {
				totalBytes += ln.Bytes.Value
			} else {
				bytesOK = false
				sections[i].UnknownBytes++
			}
		}
		if itemsOK {
			sections[i].ItemCount = Opt[int]{Value: totalItems, OK: true}
		}
		if bytesOK {
			sections[i].Bytes = Opt[int64]{Value: totalBytes, OK: true}
		}
	}
	return sections
}

// stripIcon drops a leading decorative icon glyph (Mole prints an arrow before
// section names and a circle before result lines) and surrounding spaces.
// Real redirected output can also mangle those glyphs to "?" or whitespace.
func stripIcon(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError || unicode.IsLetter(r) || unicode.IsDigit(r) || r == '(' || r == '#' {
		return s
	}
	rest := strings.TrimSpace(s[size:])
	if rest == "" {
		return s
	}
	return rest
}

func parseCleanLine(msg, raw string) CleanLine {
	ln := CleanLine{Name: msg, Raw: raw}
	if m := countedLineRE.FindStringSubmatch(msg); m != nil {
		ln.Name = strings.TrimSpace(m[1])
		if n, err := strconv.Atoi(strings.TrimSpace(m[2])); err == nil {
			ln.ItemCount = Opt[int]{Value: n, OK: true}
		}
		if b, ok := parseByteSize(strings.TrimSpace(m[4])); ok {
			ln.Bytes = Opt[int64]{Value: b, OK: true}
		}
		return ln
	}
	if m := sizedLineRE.FindStringSubmatch(msg); m != nil {
		ln.Name = strings.TrimSpace(m[1])
		// Remove-MoleItem prints one path and counts one item (file_ops.ps1).
		ln.ItemCount = Opt[int]{Value: 1, OK: true}
		if b, ok := parseByteSize(strings.TrimSpace(m[2])); ok {
			ln.Bytes = Opt[int64]{Value: b, OK: true}
		}
		return ln
	}
	// No "dry" suffix: owner cache lines carry no count or size. Keep the full
	// text as the name; both values stay Unknown.
	return ln
}

// parseByteSize converts Format-ByteSize output ("749KB", "55.3MB", "2.99GB",
// possibly with a decimal comma) to bytes. Units are binary (1024-based), as
// in PowerShell's 1KB/1MB/1GB literals used by Format-ByteSize. A zero result
// ("0B") is rejected: Mole prints 0B when Get-PathSize fails, and suppresses
// truly measured 0B batch rows (file_ops.ps1).
func parseByteSize(s string) (int64, bool) {
	m := sizeRE.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(s)))
	if m == nil {
		return 0, false
	}
	value, ok := parseDecimal(m[1])
	if !ok {
		return 0, false
	}
	var mult float64
	switch m[2] {
	case "B":
		mult = 1
	case "KB":
		mult = 1024
	case "MB":
		mult = 1024 * 1024
	case "GB":
		mult = 1024 * 1024 * 1024
	case "TB":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, false
	}
	bytes := int64(math.Round(value * mult))
	if bytes <= 0 {
		// Mole prints 0B when a size could not be measured; never a known 0.
		return 0, false
	}
	return bytes, true
}

// parseDecimal reads a number that Format-ByteSize may print with a dot or
// comma decimal separator and optional thousands separators. Mole prints at
// most two decimals, so a lone separator followed by exactly three digits is
// treated as a thousands separator.
func parseDecimal(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	lastComma := strings.LastIndex(s, ",")
	lastDot := strings.LastIndex(s, ".")
	switch {
	case lastComma >= 0 && lastDot >= 0:
		if lastComma > lastDot {
			s = strings.ReplaceAll(s, ".", "")
			s = strings.Replace(s, ",", ".", 1)
		} else {
			s = strings.ReplaceAll(s, ",", "")
		}
	case lastComma >= 0:
		if strings.Count(s, ",") > 1 || len(s)-lastComma-1 == 3 {
			s = strings.ReplaceAll(s, ",", "")
		} else {
			s = strings.Replace(s, ",", ".", 1)
		}
	case lastDot >= 0:
		if strings.Count(s, ".") > 1 || len(s)-lastDot-1 == 3 {
			s = strings.ReplaceAll(s, ".", "")
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	return v, true
}

// SectionTotals sums the section totals. Both are Unknown if any section's
// total is Unknown (it has a line with an unreadable or 0B size). The sum can
// exceed Potential space when recycled-folder lines are present, because Mole
// prints those without counting them in Potential space.
func (r CleanResult) SectionTotals() (items Opt[int], bytes Opt[int64]) {
	if len(r.Sections) == 0 {
		return Opt[int]{}, Opt[int64]{}
	}
	ti := 0
	tb := int64(0)
	itemsOK, bytesOK := true, true
	for _, s := range r.Sections {
		if s.ItemCount.OK {
			ti += s.ItemCount.Value
		} else {
			itemsOK = false
		}
		if s.Bytes.OK {
			tb += s.Bytes.Value
		} else {
			bytesOK = false
		}
	}
	if itemsOK {
		items = Opt[int]{Value: ti, OK: true}
	}
	if bytesOK {
		bytes = Opt[int64]{Value: tb, OK: true}
	}
	return items, bytes
}

// parseCleanSummary reads "Potential space: 2.99GB | Items: 589" when present.
func parseCleanSummary(text string, res *CleanResult) {
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "Potential space:") {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		space := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(parts[0]), "Potential space:"))
		if space != "" {
			res.PotentialSpace = Opt[string]{Value: space, OK: true}
			if b, ok := parseByteSize(space); ok {
				res.PotentialBytes = Opt[int64]{Value: b, OK: true}
			}
		}
		if len(parts) == 2 {
			rest := strings.TrimSpace(parts[1])
			if idx := strings.Index(rest, "Items:"); idx >= 0 {
				num := strings.TrimSpace(rest[idx+len("Items:"):])
				if n, err := strconv.Atoi(num); err == nil {
					res.ItemCount = Opt[int]{Value: n, OK: true}
				}
			}
		}
		return
	}
}
