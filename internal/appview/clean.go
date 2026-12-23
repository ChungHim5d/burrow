package appview

import (
	"fmt"

	"Burrow/internal/mole"
)

// CleanFile is one line of a section from mo clean --dry-run.
type CleanFile struct {
	Name  string `json:"name"`
	Bytes *int64 `json:"bytes"`
	Count *int   `json:"count"`
}

// CleanItem is one category (section) shown on the Clean screen.
type CleanItem struct {
	Name    string      `json:"name"`
	Note    string      `json:"note"`
	Bytes   *int64      `json:"bytes"`   // nil means nothing in the section has a known size
	AtLeast bool        `json:"atLeast"` // Bytes is a lower bound because some lines were unknown
	Files   []CleanFile `json:"files"`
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
		item := CleanItem{Name: sec.Name, Files: make([]CleanFile, 0, len(sec.Lines))}
		if item.Name == "" {
			item.Name = mole.Unknown
		}
		var knownBytes int64
		knownCount := 0
		countKnown := false
		for _, ln := range sec.Lines {
			f := CleanFile{Name: ln.Name}
			if f.Name == "" {
				f.Name = mole.Unknown
			}
			if ln.Bytes.OK {
				v := ln.Bytes.Value
				f.Bytes = &v
				knownBytes += v
			}
			if ln.ItemCount.OK {
				v := ln.ItemCount.Value
				f.Count = &v
				knownCount += v
				countKnown = true
			}
			item.Files = append(item.Files, f)
		}
		if sec.Bytes.OK {
			v := sec.Bytes.Value
			item.Bytes = &v
		} else if knownBytes > 0 {
			v := knownBytes
			item.Bytes = &v
			item.AtLeast = true
		}
		if desc, ok := sectionNotes[sec.Name]; ok {
			item.Note = desc
		} else {
			// Unknown section: use the item count for its note.
			count := sec.ItemCount
			if !count.OK && countKnown {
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

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
