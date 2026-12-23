package uninstall

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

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

// SkippedLeftover explains why a folder was not offered as a leftover, for
// example an install folder that looks like it holds the user's own files.
type SkippedLeftover struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// LeftoversView is the read-only leftover scan result for one removed app.
type LeftoversView struct {
	AppID     string            `json:"appId"`
	AppName   string            `json:"appName"`
	ScannedAt int64             `json:"scannedAt"` // ms since epoch
	Items     []LeftoverItem    `json:"items"`
	Skipped   []SkippedLeftover `json:"skipped,omitempty"`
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
	installs    []string // normalized lower-case install folders of other live entries
	names       map[string]int
	publishers  map[string]bool // exact lower-case Publisher values of installed/removed entries
	reinstalled bool            // the app (key/name/InstallLocation) is registered again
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

// resolveReal resolves symlinks and junctions along every existing component
// of p so folder comparisons use the real path, not the typed spelling.
func resolveReal(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	abs = filepath.Clean(abs)
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs[len(vol):], string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		for hops := 0; hops < 40; hops++ {
			target, rerr := os.Readlink(next)
			if rerr != nil {
				break
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(next), target)
			}
			next = resolveRealShallow(target)
		}
		cur = next
	}
	return filepath.Clean(cur)
}

func resolveRealShallow(abs string) string {
	abs = filepath.Clean(abs)
	vol := filepath.VolumeName(abs)
	rest := strings.TrimPrefix(abs[len(vol):], string(filepath.Separator))
	cur := vol + string(filepath.Separator)
	for _, part := range strings.Split(rest, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		next := filepath.Join(cur, part)
		if target, err := os.Readlink(next); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(next), target)
			}
			next = filepath.Clean(target)
		}
		cur = next
	}
	return filepath.Clean(cur)
}

func resolvedLower(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	// Expand 8.3 aliases (e.g. C:\Users\LONGNA~1\AppData) before and after
	// following links so short spellings compare equal to the real folder.
	r := resolveReal(longPathName(filepath.Clean(p)))
	return strings.ToLower(strings.TrimRight(filepath.Clean(longPathName(r)), `\`))
}

// normalizeFolder returns a safe absolute folder path or "" if it should never
// be offered: drive roots, UNC/relative paths, links in spelling, ADS names,
// Documents, ProgramData, Windows, Program Files roots, profile roots,
// %APPDATA%/%LOCALAPPDATA% or their parents (by resolved path), Public/Users
// and Burrow's own folders.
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
	lowRes := resolvedLower(clean)
	// Never %APPDATA%/%LOCALAPPDATA% (or the user profile/Public) themselves,
	// nor any parent/ancestor of them (resolved path comparison).
	appdata := resolvedLower(m.cfg.AppData)
	local := resolvedLower(m.cfg.LocalAppData)
	profile := resolvedLower(m.cfg.UserProfile)
	pub := resolvedLower(m.cfg.Env("PUBLIC"))
	if pub == "" && profile != "" {
		pub = strings.ToLower(filepath.Join(filepath.Dir(profile), "Public"))
	}
	exact := []string{appdata, local, profile, pub}
	if profile != "" {
		exact = append(exact, filepath.Dir(profile))
	}
	if appdata != "" {
		exact = append(exact, filepath.Dir(appdata))
	}
	if local != "" {
		exact = append(exact, filepath.Dir(local))
	}
	for _, sp := range exact {
		if sp != "" && lowRes == sp {
			return ""
		}
	}
	for _, a := range []string{appdata, local, profile, pub} {
		if a != "" && strings.HasPrefix(a, lowRes+`\`) {
			return ""
		}
	}
	// Keep the raw spelling out of AppData/LocalAppData/their parents too.
	lowRaw := m.normLower(clean)
	rawSpecials := []string{m.normLower(m.cfg.AppData), m.normLower(m.cfg.LocalAppData), m.normLower(m.cfg.UserProfile)}
	for _, sp := range rawSpecials {
		if sp != "" && (lowRaw == sp || filepath.Dir(sp) == lowRaw) {
			return ""
		}
	}
	// Never Burrow's own folders.
	for _, own := range m.ownFolders() {
		if lowRes == own || strings.HasPrefix(lowRes, own+`\`) || m.normLower(own) == lowRaw {
			return ""
		}
	}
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

// readOwnership reads every registered uninstall entry. Any read error makes
// the inventory incomplete so leftovers are not offered (fail closed). It
// also detects a reinstall of the same app (key, display name or
// InstallLocation registered again) and collects every Publisher value.
func (m *Manager) readOwnership(excludeKey, removedName, removedInstall, removedPublisher string) (ownership, error) {
	own := ownership{names: map[string]int{}, publishers: map[string]bool{}}
	if pub := strings.ToLower(strings.TrimSpace(removedPublisher)); pub != "" {
		own.publishers[pub] = true
	}
	reg := m.cfg.Registry
	if reg == nil {
		return own, recycle.NewUserError("Burrow could not read Windows' app list, so it won't offer leftovers.")
	}
	removedNameLow := strings.ToLower(strings.TrimSpace(removedName))
	removedLoc := normInstall(removedInstall)
	for _, root := range UninstallRoots {
		subs, err := reg.SubKeys(root)
		if err != nil {
			return own, recycle.NewUserError("Burrow could not read Windows' app list, so it won't offer leftovers.")
		}
		for _, sub := range subs {
			key := root + `\` + sub
			e, rerr := ReadEntry(reg, key)
			if rerr != nil {
				return own, recycle.NewUserError("Burrow could not read Windows' app list, so it won't offer leftovers.")
			}
			if !e.Exists {
				continue
			}
			if pub := strings.ToLower(strings.TrimSpace(e.Publisher)); pub != "" {
				own.publishers[pub] = true
			}
			isExcluded := excludeKey != "" && strings.EqualFold(key, excludeKey)
			if isExcluded {
				if !e.Gone() {
					own.reinstalled = true
				}
				continue
			}
			if e.Gone() {
				continue
			}
			if removedNameLow != "" && strings.ToLower(strings.TrimSpace(e.DisplayName)) == removedNameLow {
				own.reinstalled = true
			}
			loc := normInstall(e.InstallLocation)
			if removedLoc != "" && loc == removedLoc {
				own.reinstalled = true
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

// folderMatchesPublisher reports whether the folder's own name equals any
// installed or removed entry's Publisher (exact, case-insensitive).
func folderMatchesPublisher(path string, publishers map[string]bool) bool {
	base := strings.ToLower(strings.TrimSpace(filepath.Base(filepath.Clean(path))))
	return base != "" && publishers[base]
}

// isGamesContainer rejects install folders that are game libraries/containers
// rather than one app's folder (Steam library roots, steamapps, Games).
func (m *Manager) isGamesContainer(path string) bool {
	low := strings.ToLower(filepath.Clean(path))
	base := strings.ToLower(filepath.Base(low))
	switch base {
	case "games", "gog games", "steam", "steamapps", "steam library", "steamlibrary":
		return true
	}
	if i := strings.Index(low, `\steamapps\`); i >= 0 {
		rest := low[i+len(`\steamapps\`):]
		parts := strings.Split(rest, `\`)
		if len(parts) < 2 || parts[0] != "common" || parts[1] == "" {
			return true
		}
	}
	if m.cfg.FS != nil {
		if snap, err := m.cfg.FS.Snapshot(filepath.Join(path, "steamapps")); err == nil && snap.Exists && snap.IsDir {
			return true
		}
		if snap, err := m.cfg.FS.Snapshot(filepath.Join(path, "libraryfolder.vdf")); err == nil && snap.Exists && !snap.IsDir {
			return true
		}
	}
	return false
}

// scanLeftovers builds the candidate list. Caller holds m.mu (or is otherwise
// the only writer) and the run is finished with the registry saying gone.
func (m *Manager) scanLeftovers(r *runState) (LeftoversView, *leftoverScan, error) {
	if m.cfg.FS == nil || m.cfg.Registry == nil {
		return LeftoversView{}, nil, recycle.NewUserError("Burrow can't check leftovers right now.")
	}
	view := LeftoversView{AppID: r.listed.ID, AppName: r.entry.DisplayName, Items: []LeftoverItem{}, Skipped: []SkippedLeftover{}}
	now := m.clock.Now()
	view.ScannedAt = now.UnixMilli()
	own, err := m.readOwnership(r.entry.Key, r.entry.DisplayName, r.installLocation, r.entry.Publisher)
	if err != nil {
		return view, nil, err
	}
	if own.reinstalled {
		return view, nil, recycle.NewUserError("The app is installed again, so Burrow won't offer leftovers.")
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
		if !m.isBurrowPath(loc) && !hasOverlap(strings.ToLower(loc), own.installs) &&
			!folderMatchesPublisher(loc, own.publishers) {
			// Mole's Test-MoleInstallContentFree: an install folder that may
			// hold the user's own files is never offered. Otherwise it is
			// offered with a "Check first" tag.
			if reason := m.installFolderPersonalReason(loc); reason != "" {
				view.Skipped = append(view.Skipped, SkippedLeftover{Path: loc, Reason: reason})
			} else if m.isGamesContainer(loc) {
				view.Skipped = append(view.Skipped, SkippedLeftover{Path: loc, Reason: "It looks like a games library or container folder."})
			} else if c, ok := m.makeCandidate(loc, "install-folder", "", scan.dispName, own, sharedName); ok {
				const tag = "Check first: may hold your own files"
				if c.item.Note != "" {
					c.item.Note = tag + ". " + c.item.Note
				} else {
					c.item.Note = tag
				}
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
				if loc == "" || m.isBurrowPath(loc) || hasOverlap(strings.ToLower(loc), own.installs) || folderMatchesPublisher(loc, own.publishers) {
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
		// Recursive aggregate snapshot: file count, total size and newest
		// mtime inside, computed without following links.
		c.snapshot.TreeKnown = true
		c.snapshot.FileCount = tree.FileCount
		c.snapshot.TotalSize = tree.Size
		c.snapshot.NewestUnixNano = tree.NewestUnixNano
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
	if c.item.Kind == "install-folder" && m.isGamesContainer(loc) {
		return "It is a games library or container folder."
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
	// Re-check the registry at move time: a reinstalled app owns these folders.
	own, oerr := m.readOwnership(r.entry.Key, r.entry.DisplayName, r.installLocation, r.entry.Publisher)
	if oerr != nil {
		return "Burrow could not check Windows' app list."
	}
	if own.reinstalled {
		return "The app is installed again."
	}
	if folderMatchesPublisher(loc, own.publishers) {
		return "Its name matches an app publisher folder."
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
	// One snapshot comparison including root identity and the recursive
	// aggregate (file count, total size, newest mtime).
	now.TreeKnown = true
	now.FileCount = tree.FileCount
	now.TotalSize = tree.Size
	now.NewestUnixNano = tree.NewestUnixNano
	if !recycle.Same(now, c.snapshot) {
		return "It changed since the scan."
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
	return ""
}

// Likely personal content inside a registered install folder, following
// Mole's Test-MoleInstallContentFree (bin/uninstall.ps1:148-189): root and
// immediate child folders are inspected; folders such as saves, savegames,
// roms, projects and documents, launcher markers and virtual disk files mean
// the folder may hold the user's own work and must not be offered. Reparse
// points are left to the existing HasLinks handling, and errors, too many
// entries or a slow read leave the folder out (uncertain retains it).
var personalDirNames = map[string]bool{
	"roms": true, "saves": true, "savegames": true, "states": true, "bios": true,
	"games": true, "gog games": true, "steamapps": true, ".egstore": true,
	"projects": true, "documents": true,
}

var personalFileNames = map[string]bool{
	"galaxy-2.0.db": true, "libraryfolder.vdf": true,
}

var personalExtensions = map[string]bool{
	".vhdx": true, ".vhd": true, ".vmdk": true, ".vdi": true,
}

func personalContentReason(name string, isDir bool) string {
	low := strings.ToLower(strings.TrimSpace(name))
	if isDir {
		if personalDirNames[low] {
			return "It looks like your own files (found a \"" + name + "\" folder)."
		}
		return ""
	}
	if personalFileNames[low] ||
		(strings.HasPrefix(low, "goggame-") && strings.HasSuffix(low, ".info")) ||
		personalExtensions[strings.ToLower(filepath.Ext(low))] {
		return "It looks like your own files (found \"" + name + "\")."
	}
	return ""
}

// installFolderPersonalReason returns "" when the folder looks content-free,
// or a plain reason why it must not be offered.
func (m *Manager) installFolderPersonalReason(path string) string {
	const maxEntries = 4096
	const maxDuration = 2 * time.Second
	start := time.Now()
	entriesSeen := 0
	folders := []string{path}
	for index := 0; index < len(folders); index++ {
		folder := folders[index]
		if err := m.guard("read-dir", folder); err != nil {
			return "Burrow could not check what is inside it."
		}
		list, err := os.ReadDir(folder)
		if err != nil {
			return "Burrow could not check what is inside it."
		}
		for _, e := range list {
			entriesSeen++
			if entriesSeen > maxEntries || time.Since(start) > maxDuration {
				return "It has too much inside to check safely."
			}
			child := filepath.Join(folder, e.Name())
			snap, serr := m.cfg.FS.Snapshot(child)
			if serr != nil {
				return "Burrow could not check what is inside it."
			}
			if !snap.Exists {
				continue
			}
			if snap.Reparse {
				// Links are handled by the tree check: the item is offered
				// with HasLinks and Burrow refuses to move it. Its target is
				// never inspected here.
				continue
			}
			if reason := personalContentReason(e.Name(), snap.IsDir); reason != "" {
				return reason
			}
			if snap.IsDir && index == 0 {
				if len(folders) >= 257 {
					return "It has too much inside to check safely."
				}
				folders = append(folders, child)
			}
		}
	}
	if time.Since(start) > maxDuration {
		return "It took too long to check, so Burrow won't offer it."
	}
	return ""
}
