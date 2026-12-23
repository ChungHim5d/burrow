package uninstall

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"Burrow/internal/recycle"
)

// LeftoverItem is one leftover candidate. None is ticked by default, sizes and
// counts are nil when Unknown, and Source carries the "Burrow found" wording.
type LeftoverItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Kind      string `json:"kind"` // install-folder | appdata-folder
	Source    string `json:"source"`
	SizeBytes *int64 `json:"size_bytes"`
	ItemCount *int64 `json:"item_count"`
	Selected  bool   `json:"selected"`
	HasLinks  bool   `json:"has_links,omitempty"`
	Note      string `json:"note,omitempty"`
}

// LeftoversView is the read-only leftover scan result for one removed app.
type LeftoversView struct {
	AppID     string         `json:"appId"`
	AppName   string         `json:"appName"`
	ScannedAt int64          `json:"scannedAt"` // ms since epoch
	Items     []LeftoverItem `json:"items"`
}

type leftoverCandidate struct {
	item        LeftoverItem
	snapshot    recycle.Snapshot
	expectedDir string // %APPDATA% / %LOCALAPPDATA% for appdata-folder, "" for install-folder
	displayName string
}

type leftoverScan struct {
	appID     string
	appName   string
	items     map[string]*leftoverCandidate // by id
	paths     map[string]bool               // lower-case paths already offered
	order     []string
	moved     map[string]bool
	view      LeftoversView
	exclude   string // the removed app's own registry key
	install   string // captured InstallLocation (normalized)
	dispName  string
	movedSize map[string]*int64
}

type ownership struct {
	installs []string // normalized lower-case install folders of other live entries
	names    map[string]int
}

const leftoverSource = "Burrow found"

// Windows folders that are containers, shared or never one app's own folder
// (based on Mole's Test-MoleInstallFolder, bin/uninstall.ps1:197-263), plus
// Documents and ProgramData which Burrow never offers at all.
var neverFolderNames = map[string]bool{
	"program files": true, "program files (x86)": true, "programdata": true, "appdata": true,
	"local": true, "locallow": true, "roaming": true, "programs": true, "documents": true,
	"downloads": true, "desktop": true, "windows": true, "users": true, "package cache": true,
	"installer": true, "common files": true, "temp": true, "windowsapps": true,
	"installshield installation information": true, "uninstall information": true,
	"downloaded installations": true, "microsoft": true, "microsoft games": true,
	"common": true, "clients": true, "internet explorer": true, "windows nt": true,
	"windows defender": true, "windows mail": true, "windows media player": true,
	"windows photo viewer": true, "reference assemblies": true, "winsxs": true,
	"directx": true, "directxredist": true, "music": true, "pictures": true, "videos": true,
	"onedrive": true, "favorites": true, "saved games": true, "contacts": true, "links": true,
	"searches": true, "3d objects": true, "system volume information": true,
	"$recycle.bin": true, "recovery": true, "perflogs": true, "boot": true,
}

// normalizeFolder returns a safe absolute folder path or "" if it should never
// be offered: drive roots, UNC/relative paths, links in spelling, ADS names,
// Documents, ProgramData, Windows, Program Files roots and profile roots.
func (m *Manager) normalizeFolder(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || strings.ContainsAny(p, "\x00\"<>|?*") {
		return ""
	}
	p = strings.ReplaceAll(p, "/", `\`)
	if !driveAbsRe.MatchString(p) || strings.HasPrefix(p, `\\`) {
		return ""
	}
	for _, seg := range strings.Split(strings.TrimRight(p, `\`), `\`) {
		if seg == "" {
			continue
		}
		// Reject ADS and Win32 trimmed names (trailing dot or space).
		if strings.Contains(seg, ":") && !(len(seg) == 2 && seg[1] == ':') {
			return ""
		}
		if seg == "." || seg == ".." || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
			return ""
		}
	}
	clean := filepath.Clean(p)
	vol := filepath.VolumeName(clean)
	rest := strings.TrimPrefix(clean[len(vol):], `\`)
	if rest == "" {
		return "" // drive root
	}
	segs := strings.Split(rest, `\`)
	lowerSegs := make([]string, len(segs))
	for i, s := range segs {
		lowerSegs[i] = strings.ToLower(s)
	}
	last := lowerSegs[len(lowerSegs)-1]
	if neverFolderNames[last] {
		return ""
	}
	// Strict: never anything inside a Documents, ProgramData or Windows folder.
	for _, s := range lowerSegs {
		if s == "documents" || s == "programdata" || s == "windows" {
			return ""
		}
	}
	low := strings.ToLower(clean)
	// Never the user profile root or a shell folder directly inside it.
	profile := m.normLower(m.cfg.UserProfile)
	if profile != "" && low == profile {
		return ""
	}
	// Never Burrow's own folders.
	for _, own := range m.ownFolders() {
		if low == own || strings.HasPrefix(low, own+`\`) {
			return ""
		}
	}
	// Program Files roots themselves are container names (last == program files)
	// already rejected; subfolders are allowed.
	return clean
}

func (m *Manager) normLower(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	p = strings.ReplaceAll(p, "/", `\`)
	p = filepath.Clean(p)
	return strings.ToLower(strings.TrimRight(p, `\`))
}

func (m *Manager) ownFolders() []string {
	var out []string
	add := func(p string) {
		if v := m.normLower(p); v != "" {
			out = append(out, v)
		}
	}
	add(m.cfg.AppData + `\Burrow`)
	add(m.cfg.LocalAppData + `\Burrow`)
	if m.cfg.Self.ExePath != "" {
		add(filepath.Dir(m.cfg.Self.ExePath))
	}
	for _, p := range m.cfg.Self.OwnFolders {
		add(p)
	}
	return out
}

func (m *Manager) isBurrowPath(p string) bool {
	low := m.normLower(p)
	if low == "" {
		return false
	}
	for _, own := range m.ownFolders() {
		if low == own || strings.HasPrefix(low, own+`\`) {
			return true
		}
	}
	return false
}

// overlaps reports whether two normalized lower-case paths are equal or one
// contains the other (Mole's Test-MoleLeftoverOwnership overlap test).
func overlaps(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || strings.HasPrefix(a, b+`\`) || strings.HasPrefix(b, a+`\`)
}

func hasOverlap(p string, list []string) bool {
	for _, other := range list {
		if overlaps(p, other) {
			return true
		}
	}
	return false
}

// readOwnership reads every other registered uninstall entry. Any read error
// makes the inventory incomplete so leftovers are not offered (fail closed).
func (m *Manager) readOwnership(excludeKey string) (ownership, error) {
	own := ownership{names: map[string]int{}}
	reg := m.cfg.Registry
	if reg == nil {
		return own, recycle.NewUserError("Burrow could not read Windows' app list, so it won't offer leftovers.")
	}
	for _, root := range UninstallRoots {
		subs, err := reg.SubKeys(root)
		if err != nil {
			return own, recycle.NewUserError("Burrow could not read Windows' app list, so it won't offer leftovers.")
		}
		for _, sub := range subs {
			key := root + `\` + sub
			if excludeKey != "" && strings.EqualFold(key, excludeKey) {
				continue
			}
			e, rerr := ReadEntry(reg, key)
			if rerr != nil {
				return own, recycle.NewUserError("Burrow could not read Windows' app list, so it won't offer leftovers.")
			}
			if !e.Exists || e.Gone() {
				continue
			}
			if loc := m.normalizeFolder(e.InstallLocation); loc != "" {
				own.installs = append(own.installs, strings.ToLower(loc))
			}
			if nm := strings.ToLower(strings.TrimSpace(e.DisplayName)); nm != "" {
				own.names[nm]++
			}
		}
	}
	return own, nil
}

// scanLeftovers builds the candidate list. Caller holds m.mu (or is otherwise
// the only writer) and the run is finished with the registry saying gone.
func (m *Manager) scanLeftovers(r *runState) (LeftoversView, *leftoverScan, error) {
	if m.cfg.FS == nil || m.cfg.Registry == nil {
		return LeftoversView{}, nil, recycle.NewUserError("Burrow can't check leftovers right now.")
	}
	view := LeftoversView{AppID: r.listed.ID, AppName: r.entry.DisplayName, Items: []LeftoverItem{}}
	now := m.clock.Now()
	view.ScannedAt = now.UnixMilli()
	own, err := m.readOwnership(r.entry.Key)
	if err != nil {
		return view, nil, err
	}
	scan := &leftoverScan{
		appID: r.listed.ID, appName: r.entry.DisplayName,
		items: map[string]*leftoverCandidate{}, paths: map[string]bool{}, moved: map[string]bool{},
		exclude: r.entry.Key, dispName: strings.TrimSpace(r.entry.DisplayName),
	}
	// A folder shared by another installed app (same display name) is skipped.
	sharedName := scan.dispName != "" && own.names[strings.ToLower(scan.dispName)] > 0

	// (i) registered install folder captured before launch.
	if loc := m.normalizeFolder(r.installLocation); loc != "" {
		scan.install = strings.ToLower(loc)
		if !m.isBurrowPath(loc) && !hasOverlap(strings.ToLower(loc), own.installs) {
			if c, ok := m.makeCandidate(loc, "install-folder", "", scan.dispName, own, sharedName); ok {
				m.addCandidate(scan, c, &view)
			}
		}
	}

	// (ii) folders named exactly like the app directly inside %APPDATA% and
	// %LOCALAPPDATA% (no recursion, no token matching).
	if !sharedName && isValidExactName(scan.dispName) {
		for _, root := range []string{m.cfg.AppData, m.cfg.LocalAppData} {
			root = strings.TrimSpace(root)
			if root == "" {
				continue
			}
			rootClean, ok := m.safeAppDataRoot(root)
			if !ok {
				continue
			}
			entries, rerr := os.ReadDir(rootClean)
			if rerr != nil {
				continue
			}
			for _, e := range entries {
				if !strings.EqualFold(e.Name(), scan.dispName) {
					continue
				}
				full := filepath.Join(rootClean, e.Name())
				if scan.paths[strings.ToLower(full)] {
					continue
				}
				loc := m.normalizeFolder(full)
				if loc == "" || m.isBurrowPath(loc) || hasOverlap(strings.ToLower(loc), own.installs) {
					continue
				}
				if c, ok := m.makeCandidate(loc, "appdata-folder", rootClean, scan.dispName, own, sharedName); ok {
					c.expectedDir = rootClean
					m.addCandidate(scan, c, &view)
				}
			}
		}
	}

	sort.SliceStable(view.Items, func(i, j int) bool {
		if view.Items[i].Kind != view.Items[j].Kind {
			return view.Items[i].Kind == "install-folder"
		}
		return strings.ToLower(view.Items[i].Path) < strings.ToLower(view.Items[j].Path)
	})
	// Rebuild order to match the sorted view.
	scan.order = scan.order[:0]
	for _, it := range view.Items {
		scan.order = append(scan.order, it.ID)
	}
	return view, scan, nil
}

// safeAppDataRoot validates %APPDATA% or %LOCALAPPDATA% itself: absolute on a
// fixed drive, existing folder, not a link and no link in its parents.
func (m *Manager) safeAppDataRoot(root string) (string, bool) {
	p := filepath.Clean(strings.TrimSpace(root))
	if !driveAbsRe.MatchString(p) || strings.HasPrefix(p, `\\`) {
		return "", false
	}
	hasLink, err := m.cfg.FS.PathHasReparse(p)
	if err != nil || hasLink {
		return "", false
	}
	snap, err := m.cfg.FS.Snapshot(p)
	if err != nil || !snap.Exists || !snap.IsDir || snap.Reparse {
		return "", false
	}
	return p, true
}

func isValidExactName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, `\/:*?"<>|`+"\x00")
}

func (m *Manager) makeCandidate(path, kind, expectedDir, dispName string, own ownership, sharedName bool) (*leftoverCandidate, bool) {
	if m.cfg.FS == nil {
		return nil, false
	}
	hasLink, err := m.cfg.FS.PathHasReparse(path)
	if err != nil || hasLink {
		return nil, false
	}
	snap, err := m.cfg.FS.Snapshot(path)
	if err != nil || !snap.Exists || !snap.IsDir || snap.Reparse {
		return nil, false
	}
	// Another installed app must not own or be inside this folder.
	low := strings.ToLower(path)
	if hasOverlap(low, own.installs) {
		return nil, false
	}
	// Re-check shared-name rule (also stops install folders when another entry
	// has the same name? Install folders are checked by InstallLocation only,
	// like Mole; the exact-name AppData rule is what sharedName protects).
	_ = sharedName
	c := &leftoverCandidate{
		snapshot:    snap,
		expectedDir: expectedDir,
		displayName: dispName,
	}
	c.item = LeftoverItem{
		Name:     filepath.Base(path),
		Path:     path,
		Kind:     kind,
		Source:   leftoverSource,
		Selected: false,
	}
	tree, terr := m.cfg.FS.Tree(path)
	switch {
	case terr != nil || tree.Truncated:
		c.item.Note = "Burrow could not measure everything inside it."
	case tree.HasReparse:
		c.item.HasLinks = true
		c.item.Note = "Contains a link; Burrow won't move it."
	default:
		size := tree.Size
		count := tree.ItemCount
		c.item.SizeBytes = &size
		c.item.ItemCount = &count
	}
	return c, true
}

func (m *Manager) addCandidate(scan *leftoverScan, c *leftoverCandidate, view *LeftoversView) {
	low := strings.ToLower(c.item.Path)
	if scan.paths[low] {
		return
	}
	m.nextID++
	c.item.ID = "left-" + strconv.Itoa(m.nextID)
	scan.items[c.item.ID] = c
	scan.paths[low] = true
	scan.order = append(scan.order, c.item.ID)
	view.Items = append(view.Items, c.item)
}

// recheckLeftover re-validates one candidate immediately before moving it.
// It returns a plain reason when the item must stay where it is.
func (m *Manager) recheckLeftover(c *leftoverCandidate, r *runState) string {
	// Still inside the allowed root with a safe spelling.
	loc := m.normalizeFolder(c.item.Path)
	if loc == "" || !strings.EqualFold(loc, c.item.Path) || m.isBurrowPath(loc) {
		return "It is no longer in an allowed folder."
	}
	if c.item.Kind == "appdata-folder" {
		rootClean, ok := m.safeAppDataRoot(c.expectedDir)
		if !ok || !strings.EqualFold(filepath.Dir(loc), rootClean) {
			return "It is no longer directly inside your app data folder."
		}
		if !strings.EqualFold(filepath.Base(loc), strings.TrimSpace(r.entry.DisplayName)) {
			return "It no longer matches the app's name."
		}
	}
	hasLink, err := m.cfg.FS.PathHasReparse(loc)
	if err != nil || hasLink {
		return "It or a folder above it is now a link."
	}
	now, err := m.cfg.FS.Snapshot(loc)
	if err != nil {
		return "Burrow could not read it just now."
	}
	if !now.Exists {
		return "It is no longer there."
	}
	if now.Reparse || !now.IsDir {
		return "It changed since the scan."
	}
	tree, terr := m.cfg.FS.Tree(loc)
	if terr != nil || tree.Truncated {
		return "Burrow could not check every file inside it."
	}
	if tree.HasReparse {
		return "It contains a link, so Burrow left it alone."
	}
	if !recycle.Same(now, c.snapshot) {
		return "It changed since the scan."
	}
	// Ownership again: another app may have been installed since the scan, or
	// the shared-name situation may have changed.
	own, oerr := m.readOwnership(r.entry.Key)
	if oerr != nil {
		return "Burrow could not check which other apps use it."
	}
	low := strings.ToLower(loc)
	if hasOverlap(low, own.installs) {
		return "Another installed app uses this folder."
	}
	if c.item.Kind == "appdata-folder" {
		name := strings.ToLower(strings.TrimSpace(r.entry.DisplayName))
		if name != "" && own.names[name] > 0 {
			return "Another installed app has the same name."
		}
	}
	after, aerr := m.cfg.FS.Snapshot(loc)
	if aerr != nil || !recycle.Same(after, c.snapshot) {
		return "It changed while Burrow was checking it."
	}
	return ""
}
