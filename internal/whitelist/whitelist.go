// Package whitelist reads and edits Mole's protected list file,
// %USERPROFILE%\.config\mole\whitelist.txt, without disturbing anything the
// user wrote there.
//
// Mole 1.48.0 reads the file with PowerShell Get-Content (no -Encoding;
// lib/core/base.ps1:709-717): UTF-8 with BOM is honoured, UTF-16 with BOM is
// honoured, other files are read with the ANSI code page. Lines are trimmed,
// blank lines and lines starting '#' are ignored, and every other line is a
// pattern. Burrow preserves the existing BOM/encoding and line endings, refuses
// bytes it cannot round-trip safely, and only ever appends full paths.
package whitelist

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxFileBytes is the largest whitelist Burrow will edit or parse. A larger
// file is refused with a plain message rather than risking a slow or broken
// rewrite (Mole would retain everything if it became unreadable).
const MaxFileBytes = 1 << 20

// MaxBackups is how many whitelist backups are kept in BackupDir.
const MaxBackups = 10

// Encoding is how the whitelist file is stored.
type Encoding int

const (
	UTF8 Encoding = iota
	UTF8BOM
	UTF16LE
	UTF16BE
)

// Document is a whitelist file split into lines with its encoding, line
// endings and trailing-newline state, so writing it back changes nothing the
// user wrote.
type Document struct {
	Encoding        Encoding
	EOL             string
	Lines           []string
	TrailingNewline bool
	Exists          bool
}

// DecodeDocument parses whitelist bytes. It refuses invalid UTF-8/UTF-16,
// NUL bytes, lone carriage returns and invalid UTF-16 surrogates instead of
// guessing, because Mole treats an unreadable list as "retain everything".
func DecodeDocument(data []byte) (Document, error) {
	if len(data) > MaxFileBytes {
		return Document{}, plainError("Mole's protected list file is too large to change safely.")
	}
	doc := Document{}.zero()
	text := ""
	switch {
	case len(data) >= 3 && data[0] == 0xEF && data[1] == 0xBB && data[2] == 0xBF:
		doc.Encoding = UTF8BOM
		body := data[3:]
		if !utf8.Valid(body) {
			return Document{}, plainError("Mole's protected list file can't be read safely, so nothing was changed.")
		}
		text = string(body)
	case len(data) >= 2 && data[0] == 0xFF && data[1] == 0xFE:
		doc.Encoding = UTF16LE
		s, err := decodeUTF16(data[2:], binary.LittleEndian)
		if err != nil {
			return Document{}, err
		}
		text = s
	case len(data) >= 2 && data[0] == 0xFE && data[1] == 0xFF:
		doc.Encoding = UTF16BE
		s, err := decodeUTF16(data[2:], binary.BigEndian)
		if err != nil {
			return Document{}, err
		}
		text = s
	default:
		doc.Encoding = UTF8
		if !utf8.Valid(data) {
			return Document{}, plainError("Mole's protected list file can't be read safely, so nothing was changed.")
		}
		text = string(data)
	}
	if strings.ContainsRune(text, 0) {
		return Document{}, plainError("Mole's protected list file can't be read safely, so nothing was changed.")
	}
	// A lone CR (old Mac line ending) is not something Burrow will rewrite.
	for i := 0; i < len(text); i++ {
		if text[i] == '\r' && (i+1 >= len(text) || text[i+1] != '\n') {
			return Document{}, plainError("Mole's protected list file can't be read safely, so nothing was changed.")
		}
	}
	doc.EOL = "\r\n"
	if !strings.Contains(text, "\r\n") && strings.Contains(text, "\n") {
		doc.EOL = "\n"
	}
	doc.Exists = true
	if text == "" {
		return doc, nil
	}
	parts := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		doc.TrailingNewline = true
		parts = parts[:len(parts)-1]
	}
	for _, p := range parts {
		doc.Lines = append(doc.Lines, strings.TrimSuffix(p, "\r"))
	}
	return doc, nil
}

// zero initialises an empty new-file document: UTF-8 with BOM and CRLF, the
// form PowerShell 5.1's Get-Content reads back as Unicode correctly.
func (d Document) zero() Document {
	return Document{Encoding: UTF8BOM, EOL: "\r\n"}
}

func decodeUTF16(b []byte, order binary.ByteOrder) (string, error) {
	if len(b)%2 != 0 {
		return "", plainError("Mole's protected list file can't be read safely, so nothing was changed.")
	}
	u := make([]uint16, 0, len(b)/2)
	for i := 0; i < len(b); i += 2 {
		u = append(u, order.Uint16(b[i:i+2]))
	}
	for i := 0; i < len(u); i++ {
		c := u[i]
		if c >= 0xD800 && c <= 0xDBFF {
			if i+1 >= len(u) || u[i+1] < 0xDC00 || u[i+1] > 0xDFFF {
				return "", plainError("Mole's protected list file can't be read safely, so nothing was changed.")
			}
			i++
		} else if c >= 0xDC00 && c <= 0xDFFF {
			return "", plainError("Mole's protected list file can't be read safely, so nothing was changed.")
		}
	}
	return string(utf16.Decode(u)), nil
}

// Encode returns the bytes for doc, preserving its BOM/encoding and line
// endings.
func (d Document) Encode() []byte {
	var text strings.Builder
	for i, line := range d.Lines {
		if i > 0 {
			text.WriteString(d.EOL)
		}
		text.WriteString(line)
	}
	if d.TrailingNewline && len(d.Lines) > 0 {
		text.WriteString(d.EOL)
	}
	s := text.String()
	switch d.Encoding {
	case UTF16LE:
		return encodeUTF16(s, binary.LittleEndian, []byte{0xFF, 0xFE})
	case UTF16BE:
		return encodeUTF16(s, binary.BigEndian, []byte{0xFE, 0xFF})
	case UTF8BOM:
		return append([]byte{0xEF, 0xBB, 0xBF}, []byte(s)...)
	default:
		return []byte(s)
	}
}

func encodeUTF16(s string, order binary.ByteOrder, bom []byte) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, len(bom)+len(u)*2)
	out = append(out, bom...)
	var b [2]byte
	for _, c := range u {
		order.PutUint16(b[:], c)
		out = append(out, b[0], b[1])
	}
	return out
}

// PatternLines returns the non-comment, trimmed lines in file order, which is
// what Mole turns into patterns.
func (d Document) PatternLines() []string {
	var out []string
	for _, line := range d.Lines {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, t)
	}
	return out
}

// KeptEntry is one line Burrow itself added, recorded in kept.json.
type KeptEntry struct {
	ID        string `json:"id"`
	Line      string `json:"line"`
	LineIndex int    `json:"lineIndex"` // position of our line when appended
	AddedAt   string `json:"addedAt"`
	Backup    string `json:"backup"`
	Label     string `json:"label,omitempty"`
	PreviewID string `json:"previewId,omitempty"`
}

type keptFile struct {
	Entries []KeptEntry `json:"entries"`
}

// KeptListEntry is one row of ListKept.
type KeptListEntry struct {
	ID      string `json:"id"`
	Line    string `json:"line"`
	AddedAt string `json:"addedAt,omitempty"`
	Source  string `json:"source"` // "Added by Burrow" or "In the file"
	CanUndo bool   `json:"canUndo"`
	Note    string `json:"note,omitempty"`
	Label   string `json:"label,omitempty"`
}

// KeptList is what ListKept returns.
type KeptList struct {
	File    string          `json:"file"`
	Exists  bool            `json:"exists"`
	Entries []KeptListEntry `json:"entries"`
	Note    string          `json:"note"`
	Warning string          `json:"warning,omitempty"`
}

// BuiltinNote explains Mole's own protected places.
const BuiltinNote = "Mole also always protects places built into Mole itself, such as browser profiles and installed tools. Those are not in this list."

// AddResult reports what AddKept changed.
type AddResult struct {
	Added          []string
	AddedIndexes   []int // index in the file's lines of each added line
	AlreadyPresent []string
	Backup         string // backup file name under BackupDir, empty if none made
	CreatedFile    bool   // file did not exist before this add
}

// UndoResult reports what UndoLine changed.
type UndoResult struct {
	Removed bool
	Backup  string
}

// ReadOnlyError reports that the whitelist file cannot be written.
var WriteBlocked = plainError("Mole's protected list file can't be changed right now. It may be read-only or open in another program.")

// Store edits one whitelist file and its kept.json record.
type Store struct {
	File         string
	BackupDir    string
	KeptPath     string
	Now          func() time.Time
	ValidateOpts ValidateOptions
	// Validate overrides ValidatePath when non-nil.
	Validate func(path string) error
	// Guard, when set (tests), is called before every filesystem side effect
	// and must return an error or panic if the path is outside the sandbox.
	Guard func(op, path string) error
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Store) guard(op, p string) error {
	if s.Guard == nil {
		return nil
	}
	return s.Guard(op, p)
}

func (s *Store) readFile() (Document, []byte, error) {
	if err := s.guard("read", s.File); err != nil {
		return Document{}, nil, err
	}
	st, err := os.Stat(s.File)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			d := Document{}.zero()
			return d, nil, nil
		}
		return Document{}, nil, plainError("Mole's protected list file can't be read safely, so nothing was changed.")
	}
	if st.IsDir() {
		return Document{}, nil, plainError("Mole's protected list file can't be read safely, so nothing was changed.")
	}
	if st.Size() > MaxFileBytes {
		return Document{}, nil, plainError("Mole's protected list file is too large to change safely.")
	}
	data, err := os.ReadFile(s.File)
	if err != nil {
		return Document{}, nil, plainError("Mole's protected list file can't be read safely, so nothing was changed.")
	}
	doc, err := DecodeDocument(data)
	if err != nil {
		return Document{}, nil, err
	}
	return doc, data, nil
}

func (s *Store) writeAtomicBytes(data []byte) error {
	dir := filepath.Dir(s.File)
	if err := s.guard("mkdir", dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return WriteBlocked
	}
	if st, err := os.Stat(s.File); err == nil {
		if st.IsDir() {
			return WriteBlocked
		}
		if st.Mode().Perm()&0o222 == 0 {
			return WriteBlocked
		}
	}
	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return WriteBlocked
	}
	tmp := s.File + ".burrow-tmp-" + hex.EncodeToString(rnd[:])
	if err := s.guard("write", tmp); err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return WriteBlocked
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return WriteBlocked
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return WriteBlocked
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return WriteBlocked
	}
	if err := s.guard("rename", tmp); err != nil {
		return err
	}
	if err := s.guard("rename", s.File); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.File); err != nil {
		_ = s.guard("remove", tmp)
		_ = os.Remove(tmp)
		return WriteBlocked
	}
	return nil
}

func (s *Store) backup(data []byte) (string, error) {
	if s.BackupDir == "" {
		return "", plainError("Burrow's backup folder is not set, so nothing was changed.")
	}
	if err := s.guard("mkdir", s.BackupDir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(s.BackupDir, 0o755); err != nil {
		return "", WriteBlocked
	}
	name := "whitelist-" + s.now().Format("20060102-150405.000") + ".txt"
	path := filepath.Join(s.BackupDir, name)
	for i := 1; ; i++ {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("whitelist-%s-%d.txt", s.now().Format("20060102-150405.000"), i)
		path = filepath.Join(s.BackupDir, name)
	}
	if err := s.guard("write", path); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", WriteBlocked
	}
	s.pruneBackups()
	return name, nil
}

func (s *Store) pruneBackups() {
	entries, err := os.ReadDir(s.BackupDir)
	if err != nil {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "whitelist-") && strings.HasSuffix(e.Name(), ".txt") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	keep := MaxBackups
	for len(names) > keep {
		old := filepath.Join(s.BackupDir, names[0])
		names = names[1:]
		if s.guard("remove", old) == nil {
			_ = os.Remove(old)
		}
	}
}

// Restore puts the original bytes from backup back, or removes the file if it
// did not exist before the add.
func (s *Store) Restore(res AddResult) error {
	if res.CreatedFile {
		if err := s.guard("remove", s.File); err != nil {
			return err
		}
		if err := os.Remove(s.File); err != nil && !errors.Is(err, os.ErrNotExist) {
			return WriteBlocked
		}
		return nil
	}
	if res.Backup == "" {
		return nil
	}
	path := filepath.Join(s.BackupDir, res.Backup)
	if err := s.guard("read", path); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return errors.New("The backup of Mole's protected list file could not be read.")
	}
	return s.writeAtomicBytes(data)
}

func samePathPattern(a, b string) bool {
	trim := func(s string) string {
		s = strings.TrimSpace(s)
		return strings.TrimRight(s, `\`)
	}
	return strings.EqualFold(trim(a), trim(b))
}

// AddKept validates lines, backs up the original, appends the new full paths
// atomically and re-reads to verify. Existing duplicates are not added again.
func (s *Store) AddKept(lines []string) (AddResult, error) {
	var res AddResult
	if len(lines) == 0 {
		return res, plainError("Nothing to keep.")
	}
	for _, line := range lines {
		if s.Validate != nil {
			if err := s.Validate(line); err != nil {
				return res, err
			}
		} else if err := ValidatePath(line, s.ValidateOpts); err != nil {
			return res, err
		}
	}
	doc, original, err := s.readFile()
	if err != nil {
		return res, err
	}
	existing := doc.PatternLines()
	isPresent := func(line string) bool {
		for _, e := range existing {
			if samePathPattern(e, line) {
				return true
			}
		}
		return false
	}
	var toAdd []string
	for _, line := range lines {
		dup := isPresent(line)
		if !dup {
			for _, a := range toAdd {
				if samePathPattern(a, line) {
					dup = true
					break
				}
			}
		}
		if dup {
			res.AlreadyPresent = append(res.AlreadyPresent, line)
		} else {
			toAdd = append(toAdd, line)
		}
	}
	if len(toAdd) == 0 {
		return res, nil
	}
	res.CreatedFile = !doc.Exists
	if doc.Exists {
		name, err := s.backup(original)
		if err != nil {
			return AddResult{}, err
		}
		res.Backup = name
	}
	next := doc
	next.Exists = true
	if len(next.Lines) > 0 && !next.TrailingNewline {
		next.TrailingNewline = true
	}
	firstNew := len(next.Lines)
	next.Lines = append(append([]string{}, next.Lines...), toAdd...)
	next.TrailingNewline = true
	for i := range toAdd {
		res.AddedIndexes = append(res.AddedIndexes, firstNew+i)
	}
	if err := s.writeAtomicBytes(next.Encode()); err != nil {
		return AddResult{}, err
	}
	// Re-read and verify every added path is a pattern Mole will see.
	check, _, err := s.readFile()
	if err != nil {
		_ = s.Restore(AddResult{Backup: res.Backup, CreatedFile: res.CreatedFile})
		return AddResult{}, plainError("Mole's protected list file could not be read back after writing, so nothing was changed.")
	}
	patterns := check.PatternLines()
	for _, want := range toAdd {
		found := false
		for _, p := range patterns {
			if p == want {
				found = true
				break
			}
		}
		if !found {
			_ = s.Restore(AddResult{Backup: res.Backup, CreatedFile: res.CreatedFile})
			return AddResult{}, plainError("Mole's protected list file did not read back correctly, so nothing was changed.")
		}
	}
	res.Added = toAdd
	return res, nil
}

// UndoLine removes exactly the occurrence Burrow added: at expectedIndex
// (recorded when it appended the line) when that line still matches there,
// otherwise the single matching line. If the same line appears more than once
// and Burrow's recorded position no longer matches, it refuses rather than
// remove a line the user may have added. It leaves every other line, comment,
// edit and line ending as it is and never rewrites from a backup.
func (s *Store) UndoLine(line string, expectedIndex int) (UndoResult, error) {
	var res UndoResult
	doc, original, err := s.readFile()
	if err != nil {
		return res, err
	}
	if !doc.Exists {
		return res, nil
	}
	var matches []int
	for i, l := range doc.Lines {
		if l == line {
			matches = append(matches, i)
		}
	}
	if len(matches) == 0 {
		return res, nil
	}
	idx := -1
	if expectedIndex >= 0 && expectedIndex < len(doc.Lines) && doc.Lines[expectedIndex] == line {
		idx = expectedIndex
	} else if len(matches) == 1 {
		idx = matches[0]
	} else {
		return UndoResult{}, plainError("That line appears more than once in Mole's protected list file, so Burrow can't tell which one it added. Nothing was changed.")
	}
	name, err := s.backup(original)
	if err != nil {
		return UndoResult{}, err
	}
	res.Backup = name
	next := doc
	next.Lines = append(append([]string{}, doc.Lines[:idx]...), doc.Lines[idx+1:]...)
	if len(next.Lines) == 0 {
		next.TrailingNewline = false
	}
	if err := s.writeAtomicBytes(next.Encode()); err != nil {
		return UndoResult{}, err
	}
	check, _, err := s.readFile()
	if err != nil {
		return UndoResult{}, plainError("Mole's protected list file could not be read back after writing.")
	}
	before, after := 0, 0
	for _, l := range doc.Lines {
		if l == line {
			before++
		}
	}
	for _, l := range check.Lines {
		if l == line {
			after++
		}
	}
	if after != before-1 {
		return UndoResult{}, plainError("Mole's protected list file did not read back correctly.")
	}
	res.Removed = true
	return res, nil
}

// ReadKept returns Burrow's recorded kept entries.
func (s *Store) ReadKept() ([]KeptEntry, error) {
	if s.KeptPath == "" {
		return nil, nil
	}
	if err := s.guard("read", s.KeptPath); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(s.KeptPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, plainError("Burrow's list of kept items can't be read.")
	}
	var kf keptFile
	if err := json.Unmarshal(data, &kf); err != nil {
		return nil, plainError("Burrow's list of kept items can't be read.")
	}
	return kf.Entries, nil
}

func (s *Store) writeKept(entries []KeptEntry) error {
	if s.KeptPath == "" {
		return plainError("Burrow's data folder is not set, so nothing was changed.")
	}
	if entries == nil {
		entries = []KeptEntry{}
	}
	data, err := json.MarshalIndent(keptFile{Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	if err := s.guard("write", s.KeptPath); err != nil {
		return err
	}
	if err := s.guard("mkdir", filepath.Dir(s.KeptPath)); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.KeptPath), 0o755); err != nil {
		return WriteBlocked
	}
	tmp := s.KeptPath + ".tmp"
	if err := s.guard("write", tmp); err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return WriteBlocked
	}
	if err := s.guard("rename", tmp); err != nil {
		return err
	}
	if err := s.guard("rename", s.KeptPath); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.KeptPath); err != nil {
		_ = os.Remove(tmp)
		return WriteBlocked
	}
	return nil
}

// RecordKept appends one kept entry for each added line to kept.json.
// indexes are the line positions returned by AddKept.
func (s *Store) RecordKept(added []string, indexes []int, label, previewID, backup string) ([]KeptEntry, error) {
	entries, err := s.ReadKept()
	if err != nil {
		return nil, err
	}
	now := s.now().Format(time.RFC3339)
	var made []KeptEntry
	for i, line := range added {
		var rnd [6]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return nil, WriteBlocked
		}
		pos := -1
		if i < len(indexes) {
			pos = indexes[i]
		}
		e := KeptEntry{
			ID:        "k-" + hex.EncodeToString(rnd[:]),
			Line:      line,
			LineIndex: pos,
			AddedAt:   now,
			Backup:    backup,
			Label:     label,
			PreviewID: previewID,
		}
		entries = append(entries, e)
		made = append(made, e)
	}
	if err := s.writeKept(entries); err != nil {
		return nil, err
	}
	return made, nil
}

// RemoveKeptEntry drops one entry from kept.json.
func (s *Store) RemoveKeptEntry(id string) error {
	entries, err := s.ReadKept()
	if err != nil {
		return err
	}
	out := entries[:0]
	for _, e := range entries {
		if e.ID != id {
			out = append(out, e)
		}
	}
	return s.writeKept(out)
}

// FindKeptEntry looks up one recorded entry by id.
func (s *Store) FindKeptEntry(id string) (KeptEntry, bool, error) {
	entries, err := s.ReadKept()
	if err != nil {
		return KeptEntry{}, false, err
	}
	for _, e := range entries {
		if e.ID == id {
			return e, true, nil
		}
	}
	return KeptEntry{}, false, nil
}

// ListKept shows Burrow-added entries (undoable while the exact line is in the
// file) and the user's own pattern lines as read-only "In the file" entries.
func (s *Store) ListKept() (KeptList, error) {
	list := KeptList{File: s.File, Entries: []KeptListEntry{}, Note: BuiltinNote}
	entries, err := s.ReadKept()
	if err != nil {
		return list, err
	}
	doc, _, err := s.readFile()
	if err != nil {
		// A corrupt, too-large or unreadable file is reported, never rewritten.
		list.Exists = true
		list.Warning = err.Error()
		for _, e := range entries {
			list.Entries = append(list.Entries, KeptListEntry{
				ID: e.ID, Line: e.Line, AddedAt: e.AddedAt, Source: "Added by Burrow",
				CanUndo: false, Note: "Mole's protected list file can't be read safely.", Label: e.Label,
			})
		}
		return list, nil
	}
	list.Exists = doc.Exists
	counts := map[string]int{}
	for _, line := range doc.Lines {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		counts[t]++
	}
	for _, e := range entries {
		row := KeptListEntry{
			ID: e.ID, Line: e.Line, AddedAt: e.AddedAt, Source: "Added by Burrow", Label: e.Label,
		}
		if counts[e.Line] > 0 {
			row.CanUndo = true
			counts[e.Line]--
		} else {
			row.Note = "This line is no longer in the file."
		}
		list.Entries = append(list.Entries, row)
	}
	// User's own lines, in file order, as read-only entries.
	seen := map[string]int{}
	for _, line := range doc.Lines {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		seen[t]++
		if seen[t] <= counts[t] {
			list.Entries = append(list.Entries, KeptListEntry{
				ID:     fmt.Sprintf("file:%d", len(list.Entries)),
				Line:   t,
				Source: "In the file",
			})
		}
	}
	return list, nil
}

// CleanupTempFiles removes leftover Burrow temp files if any (used by tests).
func (s *Store) BackupNames() ([]string, error) {
	if err := s.guard("read", s.BackupDir); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.BackupDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "whitelist-") && strings.HasSuffix(e.Name(), ".txt") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}
