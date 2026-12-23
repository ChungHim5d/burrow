package appview

import (
	"fmt"

	"Burrow/internal/mole"
)

// CleanFile is one detail line in a section. Repeated names from Mole's dry
// run are merged into one line with the combined size and item count.
type CleanFile struct {
	Name         string `json:"name"`
	Bytes        *int64 `json:"bytes"` // nil when nothing in the line has a known size
	AtLeast      bool   `json:"atLeast"`
	Count        *int   `json:"count"`
	CountAtLeast bool   `json:"countAtLeast"`
}

// CleanItem is one category (section) shown on the Clean screen.
type CleanItem struct {
	Name         string      `json:"name"`
	Note         string      `json:"note"`
	Bytes        *int64      `json:"bytes"`   // nil means nothing in the section has a known size
	AtLeast      bool        `json:"atLeast"` // Bytes is a lower bound because some lines were unknown
	Count        *int        `json:"count"`
	CountAtLeast bool        `json:"countAtLeast"`
	Files        []CleanFile `json:"files"`
}

// CleanPayload is the converted mo clean --dry-run preview.
type CleanPayload struct {
	Items         []CleanItem `json:"items"`
	HeadlineBytes *int64      `json:"headlineBytes"` // Mole's "Potential space"
	ItemCount     *int        `json:"itemCount"`     // Mole's "Items: n"
	Places        int         `json:"places"`
}

// sectionNotes gives a short plain description for Mole's known sections.
// Sections not listed fall back to their item count.
var sectionNotes = map[string]string{
	"User essentials":    "Temporary files, crash reports and old logs",
	"Browser caches":     "Cached pages and files browsers rebuild on demand",
	"Application caches": "Caches apps rebuild the next time they need them",
	"Applications":       "Leftovers from apps and their updates",
	"Developer tools":    "Caches and old versions from developer tools",
	"System cleanup":     "Old system and update leftovers",
}

// ConvertClean turns parsed dry-run sections into the list the Clean screen
// draws. The headline is Mole's Potential space, which can be lower than the
// sum of sections (recycled folders are printed but not counted there).
func ConvertClean(res mole.CleanResult) CleanPayload {
	p := CleanPayload{Items: make([]CleanItem, 0, len(res.Sections))}
	if res.PotentialBytes.OK {
		v := res.PotentialBytes.Value
		p.HeadlineBytes = &v
	}
	if res.ItemCount.OK {
		v := res.ItemCount.Value
		p.ItemCount = &v
	}
	for _, sec := range res.Sections {
		if len(sec.Lines) == 0 {
			continue
		}
		item := CleanItem{Name: sec.Name}
		if item.Name == "" {
			item.Name = mole.Unknown
		}

		var knownBytes int64
		knownCount := 0
		allCountsKnown := true
		files := mergeCleanLines(sec.Lines, &knownBytes, &knownCount, &allCountsKnown)
		item.Files = files

		if sec.Bytes.OK {
			v := sec.Bytes.Value
			item.Bytes = &v
		} else if knownBytes > 0 {
			v := knownBytes
			item.Bytes = &v
			item.AtLeast = true
		}
		if sec.ItemCount.OK {
			v := sec.ItemCount.Value
			item.Count = &v
		} else if allCountsKnown {
			v := knownCount
			item.Count = &v
		} else if knownCount > 0 {
			v := knownCount
			item.Count = &v
			item.CountAtLeast = true
		}

		if desc, ok := sectionNotes[sec.Name]; ok {
			item.Note = desc
		} else {
			// Unknown section: use the item count for its note.
			count := sec.ItemCount
			if !count.OK && knownCount > 0 {
				count = mole.Opt[int]{Value: knownCount, OK: true}
			}
			if count.OK {
				item.Note = fmt.Sprintf("%d %s", count.Value, plural(count.Value, "item", "items"))
			} else {
				item.Note = "Item count unknown"
			}
		}
		p.Items = append(p.Items, item)
	}
	p.Places = len(p.Items)
	return p
}

type cleanAcc struct {
	name     string
	bytes    int64
	bytesOK  bool
	count    int
	countOK  bool
	anyCount bool
}

// mergeCleanLines groups repeated names (for example several "Error reports"
// lines) into one line with the combined size and item count. It also reports
// the section's known size and count totals.
func mergeCleanLines(lines []mole.CleanLine, knownBytes *int64, knownCount *int, allCountsKnown *bool) []CleanFile {
	order := make([]string, 0, len(lines))
	byName := map[string]*cleanAcc{}
	for _, ln := range lines {
		name := ln.Name
		if name == "" {
			name = mole.Unknown
		}
		acc := byName[name]
		if acc == nil {
			acc = &cleanAcc{name: name, bytesOK: true, countOK: true}
			byName[name] = acc
			order = append(order, name)
		}
		if ln.Bytes.OK {
			acc.bytes += ln.Bytes.Value
			*knownBytes += ln.Bytes.Value
		} else {
			acc.bytesOK = false
		}
		if ln.ItemCount.OK {
			acc.count += ln.ItemCount.Value
			acc.anyCount = true
			*knownCount += ln.ItemCount.Value
		} else {
			acc.countOK = false
			*allCountsKnown = false
		}
	}
	out := make([]CleanFile, 0, len(order))
	for _, name := range order {
		acc := byName[name]
		f := CleanFile{Name: acc.name}
		if acc.bytesOK {
			v := acc.bytes
			f.Bytes = &v
		} else if acc.bytes > 0 {
			v := acc.bytes
			f.Bytes = &v
			f.AtLeast = true
		}
		if acc.countOK {
			v := acc.count
			f.Count = &v
		} else if acc.anyCount && acc.count > 0 {
			v := acc.count
			f.Count = &v
			f.CountAtLeast = true
		}
		out = append(out, f)
	}
	return out
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
