package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type realFileState struct {
	path    string
	exists  bool
	hash    string
	modTime time.Time
	size    int64
}

func snapshotRealMoleConfig() []realFileState {
	home := os.Getenv("USERPROFILE")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	dir := filepath.Join(home, ".config", "mole")
	var out []realFileState
	for _, name := range []string{"whitelist.txt", "clean-list.txt"} {
		p := filepath.Join(dir, name)
		st := realFileState{path: p}
		info, err := os.Stat(p)
		if err != nil {
			out = append(out, st)
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			out = append(out, st)
			continue
		}
		sum := sha256.Sum256(data)
		st.exists = true
		st.hash = hex.EncodeToString(sum[:])
		st.modTime = info.ModTime()
		st.size = info.Size()
		out = append(out, st)
	}
	return out
}

// TestMain fails the root test run if any test changed the real user's Mole
// whitelist.txt or clean-list.txt (hash, size or modification time).
func TestMain(m *testing.M) {
	before := snapshotRealMoleConfig()
	code := m.Run()
	after := snapshotRealMoleConfig()
	changed := false
	for i := range before {
		b, a := before[i], after[i]
		if b.exists != a.exists || b.hash != a.hash || b.size != a.size || !b.modTime.Equal(a.modTime) {
			changed = true
			fmt.Fprintf(os.Stderr, "REAL MOLE FILE CHANGED BY TESTS: %s\n  before: %+v\n  after:  %+v\n", b.path, b, a)
		}
	}
	if changed {
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
