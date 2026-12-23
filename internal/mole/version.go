package mole

import (
	"context"
	"regexp"
	"strings"
)

// VersionInfo is the parsed output of mo --version.
type VersionInfo struct {
	// Version is the number after "Mole version", or Unknown when not found.
	Version Opt[string]
	// Raw is the full text output.
	Raw string
}

var versionRE = regexp.MustCompile(`(?m)^\s*Mole version\s+(\S+)`)

// Version runs mo --version and parses the version number from the text.
func (c *Client) Version(ctx context.Context) (VersionInfo, error) {
	out, err := c.run(ctx, "version", DefaultVersionTimeout, "--version")
	if err != nil {
		return VersionInfo{}, err
	}
	info := ParseVersion(out)
	if strings.TrimSpace(info.Raw) == "" {
		return VersionInfo{}, parseErr("version", "empty output")
	}
	return info, nil
}

// ParseVersion extracts the Mole version from mo --version text. Unexpected
// text leaves Version as Unknown instead of failing or guessing.
func ParseVersion(data []byte) VersionInfo {
	raw := strings.ReplaceAll(string(data), "\r\n", "\n")
	info := VersionInfo{Raw: raw}
	if m := versionRE.FindStringSubmatch(raw); len(m) == 2 {
		info.Version = Opt[string]{Value: m[1], OK: true}
	}
	return info
}
