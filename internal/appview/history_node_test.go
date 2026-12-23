package appview

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestHistoryModelEmptyGuardWithNode runs the Node test for the History
// screen's arithmetic (empty list guard for Math.min/max, populated and null
// testdata). Node is only needed for this test; it is skipped when absent.
func TestHistoryModelEmptyGuardWithNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH; JS history guard test skipped")
	}
	script := filepath.Join("testdata", "history_model_test.js")
	out, err := exec.Command(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node history model test failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

// TestCleanModelWithNode runs the Node test for the Clean screen's ticked
// place count and button labels. Skipped when Node is absent.
func TestCleanModelWithNode(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH; JS clean model test skipped")
	}
	script := filepath.Join("testdata", "clean_model_test.js")
	out, err := exec.Command(node, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node clean model test failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}
