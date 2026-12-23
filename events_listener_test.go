package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every event the backend emits must have a listener in the frontend, so a
// refused window close (or any other block) is never silent.
func TestEveryEmittedEventHasFrontendListener(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	emit := regexp.MustCompile(`EventsEmit\([^,]+,\s*"([^"]+)"`)
	names := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range emit.FindAllStringSubmatch(string(b), -1) {
			names[m[1]] = true
		}
	}
	for _, want := range []string{"clean-close-blocked", "recycle-close-blocked"} {
		if !names[want] {
			t.Errorf("backend no longer emits %q; update this test", want)
		}
	}
	js, err := os.ReadFile(filepath.Join("frontend", "public", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	for n := range names {
		if !strings.Contains(string(js), "EventsOn('"+n+"'") {
			t.Errorf("frontend has no EventsOn listener for %q", n)
		}
	}
}
