package appview

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"Burrow/internal/mole"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "mole", "testdata", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return b
}

func parseStatusFixture(t *testing.T, name string) []mole.Status {
	t.Helper()
	data := readFixture(t, name)
	var out []mole.Status
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		st, err := mole.ParseStatusLine([]byte(line))
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		out = append(out, st)
	}
	return out
}

func mustAnalyze(t *testing.T, name string) mole.AnalyzeResult {
	t.Helper()
	res, err := mole.ParseAnalyze(readFixture(t, name))
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return res
}

func mustApps(t *testing.T, name string) []mole.UninstallEntry {
	t.Helper()
	res, err := mole.ParseUninstallList(readFixture(t, name))
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return res
}

func mustHistory(t *testing.T, name string) mole.History {
	t.Helper()
	res, err := mole.ParseHistory(readFixture(t, name))
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return res
}
