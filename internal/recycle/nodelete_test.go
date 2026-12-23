package recycle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The comments in this package say Burrow itself never calls a permanent-
// delete function in the Recycle Bin step. This test keeps that true: no
// non-test, non-comment line of the recycle, setupfiles or uninstall packages
// may call one.
func TestRecycleStepHasNoPermanentDeleteCalls(t *testing.T) {
	banned := []string{"os.Remove(", "os.RemoveAll(", "DeleteFile", "RemoveDirectory", "SHFileOperation", "FO_DELETE", "os.Truncate("}
	for _, dir := range []string{".", filepath.Join("..", "setupfiles"), filepath.Join("..", "uninstall")} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no sources in %s: %v", dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			data, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for i, line := range strings.Split(string(data), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "//") {
					continue
				}
				for _, b := range banned {
					if strings.Contains(line, b) {
						t.Errorf("%s:%d calls %s", f, i+1, b)
					}
				}
			}
		}
	}
}
