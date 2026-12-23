package mole

import (
	"context"
	"strconv"
)

// UninstallEntry is one installed program from mo uninstall --list.
type UninstallEntry struct {
	Name      Opt[string] `json:"name"`
	ID        Opt[string] `json:"id"`
	Source    Opt[string] `json:"source"`
	Version   Opt[string] `json:"version"`
	Publisher Opt[string] `json:"publisher"`
	Path      Opt[string] `json:"path"`
	Size      Opt[string] `json:"size"`
	SizeBytes Opt[int64]  `json:"size_bytes"`
}

// UninstallList runs mo uninstall --list (read-only) and parses the JSON array.
func (c *Client) UninstallList(ctx context.Context) ([]UninstallEntry, error) {
	out, err := c.run(ctx, "uninstall", DefaultListTimeout, "uninstall", "--list")
	if err != nil {
		return nil, err
	}
	return ParseUninstallList(out)
}

// UninstallListRescan runs `mo uninstall --list --rescan`. In Mole 1.48.0
// --rescan is a documented, read-only option (bin/uninstall.ps1:66, 1339,
// 1627); with --list it only bypasses and refreshes Mole's 24-hour app cache.
func (c *Client) UninstallListRescan(ctx context.Context) ([]UninstallEntry, error) {
	out, err := c.run(ctx, "uninstall", DefaultListTimeout, "uninstall", "--list", "--rescan")
	if err != nil {
		return nil, err
	}
	return ParseUninstallList(out)
}

// ParseUninstallList parses the JSON array printed by mo uninstall --list.
func ParseUninstallList(data []byte) ([]UninstallEntry, error) {
	const cmd = "uninstall"
	trimmed := trimJSON(data)
	if len(trimmed) == 0 {
		return nil, parseErr(cmd, "empty output")
	}
	if trimmed[0] != '[' {
		return nil, parseErr(cmd, "expected a JSON array, got %q", preview(trimmed))
	}
	list, err := decodeOptionalArray[UninstallEntry](cmd, "entry", trimmed)
	if err != nil {
		return nil, err
	}
	entries := list.Value
	for i := range entries {
		e := &entries[i]
		if err := requireString(e.Name, cmd, fieldAt("name", i)); err != nil {
			return nil, err
		}
		if err := requireString(e.ID, cmd, fieldAt("id", i)); err != nil {
			return nil, err
		}
		if err := requireString(e.Source, cmd, fieldAt("source", i)); err != nil {
			return nil, err
		}
	}
	return entries, nil
}

func fieldAt(name string, i int) string {
	return name + " (entry " + strconv.Itoa(i) + ")"
}
