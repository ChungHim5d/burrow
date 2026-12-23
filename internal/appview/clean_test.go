package appview

import (
	"testing"

	"Burrow/internal/mole"
)

func TestConvertCleanTestdata(t *testing.T) {
	text := string(readFixture(t, "clean-dry-run.txt"))
	sections := mole.ParseCleanSections(text)
	if len(sections) == 0 {
		t.Fatal("no sections parsed from testdata")
	}
	potential := int64(181_800_000)
	res := mole.CleanResult{
		Sections:       sections,
		PotentialBytes: mole.Opt[int64]{Value: potential, OK: true},
		ItemCount:      mole.Opt[int]{Value: 13, OK: true},
	}
	p := ConvertClean(res)
	if p.HeadlineBytes == nil || *p.HeadlineBytes != potential {
		t.Fatalf("headline = %v, want Mole Potential space %d", p.HeadlineBytes, potential)
	}
	if p.Places != len(p.Items) || len(p.Items) < 3 {
		t.Fatalf("places = %d, items = %d", p.Places, len(p.Items))
	}
	byName := map[string]CleanItem{}
	for _, it := range p.Items {
		byName[it.Name] = it
		if len(it.Files) == 0 {
			t.Errorf("section %q has no files", it.Name)
		}
		if it.Note == "" {
			t.Errorf("section %q has no note", it.Name)
		}
	}
	ue, ok := byName["User essentials"]
	if !ok {
		t.Fatalf("missing User essentials section, got %v", byName)
	}
	if ue.Note != sectionNotes["User essentials"] {
		t.Errorf("known section note = %q", ue.Note)
	}
	if ue.Bytes == nil || ue.AtLeast {
		t.Errorf("User essentials sizes are all known: %+v", ue)
	}
	if ue.Count == nil || *ue.Count != 7 || ue.CountAtLeast {
		t.Errorf("User essentials item count = %+v, want 7 known", ue.Count)
	}
	// The two repeated "错误报告" lines are merged into one detail line with
	// the combined size and count; the other two names stay separate.
	if len(ue.Files) != 3 {
		t.Fatalf("User essentials files = %d, want 3 merged lines: %+v", len(ue.Files), ue.Files)
	}
	var errReports *CleanFile
	for i := range ue.Files {
		if ue.Files[i].Name == "错误报告" {
			errReports = &ue.Files[i]
		}
	}
	if errReports == nil {
		t.Fatalf("merged 错误报告 line missing: %+v", ue.Files)
	}
	if errReports.Count == nil || *errReports.Count != 2 || errReports.AtLeast || errReports.Bytes == nil {
		t.Errorf("merged 错误报告 = %+v, want 2 items and a known combined size", errReports)
	}
	// Developer tools has a single line with no size or count: both stay
	// Unknown (nil), never zero.
	dev, ok := byName["Developer tools"]
	if !ok {
		t.Fatal("missing Developer tools section")
	}
	if dev.Bytes != nil || dev.AtLeast {
		t.Errorf("Developer tools has nothing known and should be Unknown, got %+v", dev)
	}
	if dev.Count != nil || dev.CountAtLeast {
		t.Errorf("Developer tools count should be Unknown, got %+v", dev.Count)
	}
	if dev.Note != sectionNotes["Developer tools"] {
		t.Errorf("Developer tools note = %q", dev.Note)
	}
	// System cleanup has only "Nothing to tidy": not a result.
	if _, ok := byName["System cleanup"]; ok {
		t.Error("empty section System cleanup should be skipped")
	}
}

func TestConvertCleanUnknownAndMixed(t *testing.T) {
	text := `Preamble
Browser caches
   Cache A (2 items, 5.0MB dry)
   Cache B (1 item, 0B dry)
   Owner cache
Tools
   Tool X (3 items, 4KB dry)
   Tool Y (1 item, 12KB dry)
Mystery
   Unknown thing
Empty
 ======================================================================
`
	sections := mole.ParseCleanSections(text)
	res := mole.CleanResult{Sections: sections}
	p := ConvertClean(res)
	if p.HeadlineBytes != nil {
		t.Fatalf("headline should be Unknown without Potential space, got %v", *p.HeadlineBytes)
	}
	byName := map[string]CleanItem{}
	for _, it := range p.Items {
		byName[it.Name] = it
	}
	// Mixed known + unknown lines: lower bound, 0B counts as unknown.
	bc := byName["Browser caches"]
	if !bc.AtLeast || bc.Bytes == nil {
		t.Fatalf("Browser caches = %+v, want AtLeast lower bound", bc)
	}
	if *bc.Bytes != 5*1024*1024 {
		t.Errorf("lower bound = %d, want 5 MiB (0B line ignored)", *bc.Bytes)
	}
	if len(bc.Files) != 3 {
		t.Fatalf("files = %d, want 3", len(bc.Files))
	}
	if bc.Files[1].Bytes != nil || bc.Files[2].Bytes != nil {
		t.Error("0B and size-less lines must have nil bytes")
	}
	// Unknown section uses its item count as the note.
	tools := byName["Tools"]
	if tools.Note != "4 items" {
		t.Errorf("Tools note = %q, want %q", tools.Note, "4 items")
	}
	// Unknown section with no sizes known at all: Unknown, not zero.
	mystery, ok := byName["Mystery"]
	if !ok {
		t.Fatal("Mystery section missing")
	}
	if mystery.Bytes != nil || mystery.AtLeast {
		t.Errorf("Mystery should be Unknown (nil bytes), got %+v", mystery)
	}
	if mystery.Note != "Item count unknown" {
		t.Errorf("Mystery note = %q", mystery.Note)
	}
	if _, ok := byName["Empty"]; ok {
		t.Error("empty section should be skipped")
	}
}

func TestConvertCleanSingletonNote(t *testing.T) {
	sections := mole.ParseCleanSections("Custom\n   Only one (1 item, 2KB dry)\n ====\n")
	p := ConvertClean(mole.CleanResult{Sections: sections})
	if len(p.Items) != 1 || p.Items[0].Note != "1 item" {
		t.Fatalf("items = %+v", p.Items)
	}
	if p.Places != 1 {
		t.Fatalf("places = %d", p.Places)
	}
}

func TestConvertCleanNoSections(t *testing.T) {
	p := ConvertClean(mole.CleanResult{})
	if p.Items == nil || len(p.Items) != 0 {
		t.Fatalf("items = %#v, want empty non-nil slice", p.Items)
	}
	if p.HeadlineBytes != nil {
		t.Fatal("headline must be nil when Potential space is absent")
	}
}

func TestConvertCleanMergesRepeatedNamesWithTotals(t *testing.T) {
	text := `User essentials
   Error reports (1 item, 10.0MB dry)
   Error reports (2 items, 5.0MB dry)
   Temp files (3 items, 4.0MB dry)
No counts
   Known count (2 items, 1.0MB dry)
   Unknown count
`
	sections := mole.ParseCleanSections(text)
	p := ConvertClean(mole.CleanResult{Sections: sections})
	if len(p.Items) != 2 {
		t.Fatalf("items = %+v", p.Items)
	}
	ue := p.Items[0]
	if len(ue.Files) != 2 {
		t.Fatalf("merged files = %d, want 2: %+v", len(ue.Files), ue.Files)
	}
	er := ue.Files[0]
	if er.Name != "Error reports" || er.Bytes == nil || *er.Bytes != 15*1024*1024 || er.AtLeast {
		t.Errorf("merged Error reports = %+v", er)
	}
	if er.Count == nil || *er.Count != 3 || er.CountAtLeast {
		t.Errorf("merged Error reports count = %+v (atLeast=%v), want 3", er.Count, er.CountAtLeast)
	}
	if ue.Bytes == nil || *ue.Bytes != 19*1024*1024 || ue.Count == nil || *ue.Count != 6 {
		t.Errorf("section totals = %+v", ue)
	}
	nc := p.Items[1]
	if len(nc.Files) != 2 {
		t.Fatalf("no-count files = %d, want 2: %+v", len(nc.Files), nc.Files)
	}
	// Entirely unknown line: nothing known, not zero.
	if nc.Files[1].Bytes != nil || nc.Files[1].Count != nil || nc.Files[1].AtLeast || nc.Files[1].CountAtLeast {
		t.Errorf("unknown line = %+v, want all nil/false", nc.Files[1])
	}
	// Known sums are lower bounds because one line is unknown.
	if nc.Bytes == nil || *nc.Bytes != 1*1024*1024 || !nc.AtLeast {
		t.Errorf("section size = %+v atLeast=%v, want 1 MiB AtLeast", nc.Bytes, nc.AtLeast)
	}
	if nc.Count == nil || *nc.Count != 2 || !nc.CountAtLeast {
		t.Errorf("section count = %+v atLeast=%v, want 2 AtLeast", nc.Count, nc.CountAtLeast)
	}
	if nc.Note != "2 items" {
		t.Errorf("unknown section note = %q, want %q", nc.Note, "2 items")
	}
}
