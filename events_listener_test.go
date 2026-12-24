package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// emittedEvents returns the event names the backend sends with EventsEmit.
func emittedEvents(t *testing.T) []string {
	t.Helper()
	files, _ := filepath.Glob("*.go")
	emit := regexp.MustCompile(`EventsEmit\([^,]+,\s*"([^"]+)"`)
	seen := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range emit.FindAllStringSubmatch(string(b), -1) {
			seen[m[1]] = true
		}
	}
	names := make([]string, 0, len(seen))
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// TestEveryEmittedEventHasFrontendListener checks that every event the backend
// emits has a frontend listener, and runs the close-blocked handler block from
// app.js in Node to check what it actually does: the message is shown on every
// page, persists across redraws, falls back to plain words, is escaped, and is
// cleared (so normal closing works again) when the run finishes.
func TestEveryEmittedEventHasFrontendListener(t *testing.T) {
	names := emittedEvents(t)
	has := func(want string) bool {
		for _, n := range names {
			if n == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"clean-close-blocked", "recycle-close-blocked"} {
		if !has(want) {
			t.Errorf("backend no longer emits %q; update this test", want)
		}
	}

	jsBytes, err := os.ReadFile(filepath.Join("frontend", "public", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(jsBytes)

	// The handler block must be wired into the page shell, the boot listener
	// registration, the clean-finished clears and the Recycle Bin clears.
	for _, needle := range []string{
		"mainEl.innerHTML = closeBlockedScreen(ui, pickScreen(), animate);",
		"wireCloseBlockedEvents(window.runtime, ui, {",
	} {
		if !strings.Contains(js, needle) {
			t.Errorf("app.js is missing the close-blocked wiring %q", needle)
		}
	}
	if n := strings.Count(js, "clearCloseBlocked(ui, { cleared: hideToast }, 'clean-close-blocked')"); n < 2 {
		t.Errorf("app.js clears the clean close-blocked message %d times; want the result screen and the poll that runs on any page", n)
	}
	if n := strings.Count(js, "clearCloseBlocked(ui, { cleared: hideToast }, 'recycle-close-blocked')"); n < 2 {
		t.Errorf("app.js clears the recycle close-blocked message %d times; want setup-files and leftovers moves", n)
	}

	startMark, endMark := "// [close-blocked-events:start]", "// [close-blocked-events:end]"
	i, j := strings.Index(js, startMark), strings.Index(js, endMark)
	if i < 0 || j < 0 || j < i {
		t.Fatal("app.js has no close-blocked-events block")
	}
	block := js[i+len(startMark) : j]

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not on PATH; frontend close-event runtime test skipped")
	}
	emittedJSON, err := json.Marshal(names)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "block.js"), []byte(block), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := strings.Replace(closeEventsHarness, "__EMITTED__", string(emittedJSON), 1)
	testPath := filepath.Join(dir, "close_events_test.js")
	if err := os.WriteFile(testPath, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, testPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node close-event runtime test failed: %v\n%s", err, out)
	}
	t.Logf("%s", out)
}

const closeEventsHarness = `// Node test for the close-blocked handler block extracted from app.js.
const assert = require('assert');
const fs = require('fs');
const path = require('path');

const block = fs.readFileSync(path.join(__dirname, 'block.js'), 'utf8');
const emitted = __EMITTED__;
const WARN = '<svg class="warn"></svg>';
const esc = v => String(v ?? '').replace(/[&<>"']/g, c => '&#' + c.charCodeAt(0) + ';');
const api = new Function('WARN', 'esc', block +
  '\nreturn { CLOSE_BLOCKED_FALLBACK, closeBlockedText, closeBlockedHtml, closeBlockedScreen, wireCloseBlockedEvents, clearCloseBlocked };'
)(WARN, esc);

// 1. Every event the backend emits is registered, once.
const listeners = {};
let registeredCalls = 0;
const runtime = { EventsOn(name, cb) { registeredCalls++; listeners[name] = cb; } };
const ui = { closeMsg: null };
let shown = [];
let cleared = 0;
api.wireCloseBlockedEvents(runtime, ui, { showed: m => shown.push(m), cleared: () => cleared++ });
const registered = Object.keys(listeners).sort();
assert.strictEqual(registeredCalls, registered.length, 'an event was registered twice');
for (const name of emitted) assert.ok(registered.includes(name), 'no frontend listener for backend event ' + name);
assert.deepStrictEqual(registered, Object.keys(api.CLOSE_BLOCKED_FALLBACK).sort(),
  'close-event listeners and built-in fallback messages must cover the same events');

// 2. A blocked close keeps the backend message and shows it on every page.
for (const name of registered) {
  const msg = 'Backend message for ' + name;
  listeners[name](msg);
  assert.strictEqual(ui.closeMsg, msg);
  assert.strictEqual(ui.closeBlockedEvent, name);
  assert.strictEqual(shown[shown.length - 1], msg, 'toast did not get the message');
  for (const section of ['clean', 'status', 'disk', 'apps', 'history', 'settings']) {
    const page = '<section data-page="' + section + '">page content</section>';
    const html = api.closeBlockedScreen({ ...ui, section }, page, false);
    assert.ok(html.includes('close-blocked'), 'banner missing on page ' + section);
    assert.ok(html.includes(msg), 'message missing on page ' + section);
    assert.ok(html.includes(page), 'page content lost on ' + section);
  }
}

// 3. Blank or non-string payloads show the built-in plain words.
for (const name of registered) {
  for (const payload of ['', '   ', null, undefined, 42, {}]) {
    listeners[name](payload);
    assert.strictEqual(ui.closeMsg, api.CLOSE_BLOCKED_FALLBACK[name],
      'fallback missing for ' + name + ' with payload ' + JSON.stringify(payload));
    assert.ok(ui.closeMsg && ui.closeMsg.length > 20);
  }
}

// 4. Backend text is escaped before it reaches the page.
listeners['clean-close-blocked']('Clean <img src=x onerror=alert(1)> & "quoted"');
const htmlEsc = api.closeBlockedScreen(ui, '<p>Clean page</p>', false);
assert.ok(!htmlEsc.includes('<img'), 'message HTML was not escaped');
assert.ok(htmlEsc.includes('&#60;img'));
assert.ok(htmlEsc.includes('&#34;quoted&#34;'));

// 5. The clean finishing clears the message and the banner; clearing a
// different event leaves it alone; the render adds the enter class only when asked.
const shellAnimate = api.closeBlockedScreen({ closeMsg: null }, '<p>x</p>', true);
assert.ok(shellAnimate.includes('class="screen enter"'));
assert.ok(!shellAnimate.includes('close-blocked'));
assert.ok(!api.closeBlockedScreen({ closeMsg: null }, '<p>x</p>', false).includes('class="screen enter"'));
assert.strictEqual(api.clearCloseBlocked(ui, { cleared: () => cleared++ }, 'recycle-close-blocked'), false,
  'clearing the recycle event must not clear a clean message');
assert.ok(ui.closeMsg, 'clean message disappeared');
assert.strictEqual(cleared, 0);
assert.strictEqual(api.clearCloseBlocked(ui, { cleared: () => cleared++ }, 'clean-close-blocked'), true);
assert.strictEqual(ui.closeMsg, null);
assert.strictEqual(ui.closeBlockedEvent, null);
assert.strictEqual(cleared, 1);
const htmlClear = api.closeBlockedScreen(ui, '<p>result</p>', false);
assert.ok(!htmlClear.includes('close-blocked'), 'banner must go when the clean finishes');
assert.ok(htmlClear.includes('<p>result</p>'));
assert.strictEqual(api.clearCloseBlocked(ui, { cleared: () => cleared++ }, 'clean-close-blocked'), false,
  'second clear after the clean finished must do nothing');
assert.strictEqual(cleared, 1);

// 6. A Recycle Bin move blocked close shows its message and clears when the move ends.
listeners['recycle-close-blocked']('Files are still moving');
assert.strictEqual(ui.closeBlockedEvent, 'recycle-close-blocked');
assert.ok(api.closeBlockedScreen(ui, '<p>setup</p>', false).includes('Files are still moving'));
assert.strictEqual(api.clearCloseBlocked(ui, { cleared: () => cleared++ }, 'recycle-close-blocked'), true);
assert.strictEqual(ui.closeMsg, null);
assert.strictEqual(cleared, 2);
assert.ok(!api.closeBlockedScreen(ui, '<p>setup</p>', false).includes('close-blocked'));
assert.strictEqual(api.closeBlockedHtml(''), '');

console.log('close-event runtime test: 6 groups ok');
`
