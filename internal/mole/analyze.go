package mole

import (
	"context"
	"encoding/json"
	"strings"
)

// Scan status values reported by mo analyze.
const (
	ScanComplete    = "complete"
	ScanPartial     = "partial"
	ScanUnavailable = "unavailable"
)

// AnalyzeResult is the output of mo analyze --json <path>.
type AnalyzeResult struct {
	ScanStatus Opt[string]         `json:"scan_status"`
	Path       Opt[string]         `json:"path"`
	Entries    Opt[[]AnalyzeEntry] `json:"entries"`
	LargeFiles Opt[[]LargeFile]    `json:"large_files"`
	TotalSize  Opt[int64]          `json:"total_size"`
	TotalFiles Opt[int64]          `json:"total_files"`
}

// AnalyzeEntry is one item in a scanned folder.
type AnalyzeEntry struct {
	Name       Opt[string] `json:"name"`
	Path       Opt[string] `json:"path"`
	Size       Opt[int64]  `json:"size"`
	IsDir      Opt[bool]   `json:"is_dir"`
	ScanStatus Opt[string] `json:"scan_status"`
}

// LargeFile is one entry from the large_files list.
type LargeFile struct {
	Name Opt[string] `json:"name"`
	Path Opt[string] `json:"path"`
	Size Opt[int64]  `json:"size"`
}

type analyzeWire struct {
	ScanStatus Opt[string]     `json:"scan_status"`
	Path       Opt[string]     `json:"path"`
	Entries    json.RawMessage `json:"entries"`
	LargeFiles json.RawMessage `json:"large_files"`
	TotalSize  Opt[int64]      `json:"total_size"`
	TotalFiles Opt[int64]      `json:"total_files"`
}

// Analyze runs mo analyze --json <path> and parses the result.
func (c *Client) Analyze(ctx context.Context, path string) (AnalyzeResult, error) {
	if strings.TrimSpace(path) == "" {
		return AnalyzeResult{}, parseErr("analyze", "path is empty")
	}
	out, err := c.run(ctx, "analyze", DefaultAnalyzeTimeout, "analyze", "--json", path)
	if err != nil {
		return AnalyzeResult{}, err
	}
	return ParseAnalyze(out)
}

// ParseAnalyze parses the JSON printed by mo analyze.
func ParseAnalyze(data []byte) (AnalyzeResult, error) {
	const cmd = "analyze"
	var w analyzeWire
	if err := decodeObject(cmd, data, &w); err != nil {
		return AnalyzeResult{}, err
	}
	if err := requireString(w.ScanStatus, cmd, "scan_status"); err != nil {
		return AnalyzeResult{}, err
	}
	switch w.ScanStatus.Value {
	case ScanComplete, ScanPartial, ScanUnavailable:
	default:
		w.ScanStatus = Opt[string]{Value: Unknown, OK: true}
	}
	res := AnalyzeResult{
		ScanStatus: w.ScanStatus,
		Path:       w.Path,
		TotalSize:  w.TotalSize,
		TotalFiles: w.TotalFiles,
	}
	entries, err := decodeOptionalArray[AnalyzeEntry](cmd, "entries", w.Entries)
	if err != nil {
		return AnalyzeResult{}, err
	}
	if entries.OK {
		for i := range entries.Value {
			e := &entries.Value[i]
			if e.ScanStatus.OK {
				switch e.ScanStatus.Value {
				case ScanComplete, ScanPartial, ScanUnavailable:
				default:
					e.ScanStatus = Opt[string]{Value: Unknown, OK: true}
				}
			}
		}
	}
	res.Entries = entries
	files, err := decodeOptionalArray[LargeFile](cmd, "large_files", w.LargeFiles)
	if err != nil {
		return AnalyzeResult{}, err
	}
	res.LargeFiles = files
	return res, nil
}

// decodeOptionalArray decodes a JSON array field, keeping missing/null
// distinct from an empty array. Elements that are null become errors.
func decodeOptionalArray[T any](command, field string, raw json.RawMessage) (Opt[[]T], error) {
	trimmed := trimJSON(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return Opt[[]T]{}, nil
	}
	if trimmed[0] != '[' {
		return Opt[[]T]{}, parseErr(command, "field %q is not an array", field)
	}
	var items []json.RawMessage
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return Opt[[]T]{}, parseErr(command, "invalid JSON in field %q: %v", field, err)
	}
	out := make([]T, 0, len(items))
	for i, item := range items {
		t := trimJSON(item)
		if len(t) == 0 || string(t) == "null" {
			return Opt[[]T]{}, parseErr(command, "%s[%d] is null", field, i)
		}
		if t[0] != '{' {
			return Opt[[]T]{}, parseErr(command, "%s[%d] is not an object", field, i)
		}
		var v T
		if err := json.Unmarshal(t, &v); err != nil {
			return Opt[[]T]{}, parseErr(command, "%s[%d]: %v", field, i, err)
		}
		out = append(out, v)
	}
	return Opt[[]T]{Value: out, OK: true}, nil
}

func trimJSON(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\n' || b[0] == '\r' || b[0] == '\t') {
		b = b[1:]
	}
	for len(b) > 0 {
		c := b[len(b)-1]
		if c == ' ' || c == '\n' || c == '\r' || c == '\t' {
			b = b[:len(b)-1]
			continue
		}
		break
	}
	return b
}
