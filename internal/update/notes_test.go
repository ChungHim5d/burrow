package update

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestSanitizeNotesHTMLScriptsAndImages(t *testing.T) {
	in := `<h1>Fixes</h1>
<p>Hello <b>world</b> &amp; friends</p>
<script>alert("xss")</script>
<style>body { color: red; }</style>
<ul><li>One</li><li>Two</li></ul>
<p>Image <img src="x" onerror="alert(1)"> gone</p>
<div>Line<br>break</div>`
	out := SanitizeNotes(in)
	for _, bad := range []string{"<", ">", "alert", "xss", "color: red", "onerror", "img", "script", "style"} {
		if strings.Contains(strings.ToLower(out), bad) {
			t.Errorf("sanitized notes still contain %q:\n%s", bad, out)
		}
	}
	for _, want := range []string{"Fixes", "Hello world & friends", "- One", "- Two", "Image gone", "Line\nbreak"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestSanitizeNotesMalformedHTMLAndEntities(t *testing.T) {
	in := `Fish &amp; chips &lt;b&gt;not bold&lt;/b&gt; &#39;quoted&#39; &quot;yes&quot;
<script>never closed <img src=x onerror=alert(1)
unterminated <img src=x onerror=alert(1)`
	out := SanitizeNotes(in)
	if strings.Contains(out, "<") || strings.Contains(strings.ToLower(out), "onerror") || strings.Contains(out, "script") {
		t.Fatalf("unsafe output: %q", out)
	}
	if !strings.Contains(out, `Fish & chips not bold 'quoted' "yes"`) {
		t.Fatalf("entities not decoded: %q", out)
	}

	// Double-encoded markup is still reduced to text without tags.
	enc := SanitizeNotes(`&amp;lt;script&amp;gt;bad&amp;lt;/script&amp;gt; ok`)
	if strings.Contains(enc, "bad") || strings.Contains(enc, "<") {
		t.Fatalf("encoded script leaked: %q", enc)
	}
	if !strings.Contains(enc, "ok") {
		t.Fatalf("text lost: %q", enc)
	}
}

func TestSanitizeNotesMarkdown(t *testing.T) {
	in := "## What's new\n\n" +
		"- **Fast** scan for *everyone*\n" +
		"- See [docs](https://example.com/x) and `mo status`\n" +
		"- ~~Old~~ new\n\n" +
		"```\ncode line\n```\n\n" +
		"---\n" +
		"> quoted\n" +
		"1. first\n" +
		"* staring item"
	out := SanitizeNotes(in)
	if strings.ContainsAny(out, "#*`~[]{}\\") {
		t.Errorf("markdown markers left in:\n%s", out)
	}
	for _, want := range []string{
		"What's new",
		"- Fast scan for everyone",
		"- See docs (https://example.com/x) and mo status",
		"- Old new",
		"code line",
		"quoted",
		"1. first",
		"- staring item",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "---") {
		t.Errorf("horizontal rule kept:\n%s", out)
	}
}

func TestCheckSanitizesReleaseNotesAndCache(t *testing.T) {
	body := "## Fixes\n<script>alert(1)</script>\n- Fixed **bugs** &amp; crashes"
	releases := `[{"tag_name":"V1.49.0-windows","body":` + mustJSON(t, body) + `,"draft":false,"prerelease":false}]`
	calls := 0
	statePath := t.TempDir() + "/state.json"
	c := &Checker{
		Now:       func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) },
		Fetch:     fakeFetch(releases, &calls),
		StatePath: statePath,
	}
	n, err := c.Check(t.Context(), "Mole version 1.48.0", false)
	if err != nil || n == nil {
		t.Fatalf("Check = %+v, %v", n, err)
	}
	if strings.Contains(n.Notes, "<") || strings.Contains(n.Notes, "alert") || strings.Contains(n.Notes, "**") || strings.Contains(n.Notes, "&amp;") {
		t.Fatalf("notes not sanitized: %q", n.Notes)
	}
	if !strings.Contains(n.Notes, "Fixes") || !strings.Contains(n.Notes, "- Fixed bugs & crashes") {
		t.Fatalf("notes = %q", n.Notes)
	}
	// Cached notice is also plain text.
	c2 := &Checker{StatePath: statePath}
	if cn := c2.Cached(); cn == nil || cn.Notes != n.Notes {
		t.Fatalf("cached notes = %+v, want %q", cn, n.Notes)
	}
}

func mustJSON(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
