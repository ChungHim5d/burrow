package recycle

import (
	"path/filepath"
	"testing"

	"Burrow/internal/audit"
)

// TestRecycleStepHasNoPermanentDeleteCalls keeps the Recycle Bin step (and
// every other Burrow package) free of permanent-delete, unlink and move calls.
// It resolves renamed and dot imports and only allows Burrow's short list of
// its own temp/state files in internal/testsandbox.
func TestRecycleStepHasNoPermanentDeleteCalls(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if hits := audit.ScanNoPermanentDelete(root); len(hits) > 0 {
		t.Fatalf("permanent delete/move calls found:\n  %v", hits)
	}
}
