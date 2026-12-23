package update

import (
	"html"
	"regexp"
	"strings"
)

// Release notes arrive as Markdown that may contain HTML. Burrow only shows
// them as plain text (the frontend uses textContent), and SanitizeNotes strips
// HTML, scripts and styles and turns Markdown into readable text first.
var (
	scriptStyleRE = regexp.MustCompile(`(?is)<\s*(script|style)\b[^>]*>.*?<\s*/\s*(script|style)\s*>`)
	// Unclosed script/style tags: drop them and everything after them.
	unclosedScriptStyleRE = regexp.MustCompile(`(?is)<\s*(script|style)\b[^>]*>.*$`)
	commentRE             = regexp.MustCompile(`(?s)<!--.*?-->`)
	brRE                  = regexp.MustCompile(`(?i)<\s*br\s*/?\s*>`)
	liOpenRE              = regexp.MustCompile(`(?i)<\s*li\b[^>]*>`)
	liCloseRE             = regexp.MustCompile(`(?i)<\s*/\s*li\s*>`)
	blockTagRE            = regexp.MustCompile(`(?i)<\s*/?\s*(p|div|ul|ol|h[1-6]|tr|table|blockquote|pre|section|article|header|footer)\b[^>]*>`)
	tagRE                 = regexp.MustCompile(`(?s)<[A-Za-z/!][^>]*>`)
	// Unterminated tag at the end of a line, e.g. "<img src=x onerror=...".
	strayTagRE = regexp.MustCompile(`(?m)<[A-Za-z/!][^>\n]*$`)

	fenceRE       = regexp.MustCompile("(?m)^\\s*```[^\\n]*\\n?")
	headingRE     = regexp.MustCompile(`(?m)^[ \t]{0,3}#{1,6}[ \t]+`)
	headingTailRE = regexp.MustCompile(`(?m)[ \t]+#+[ \t]*$`)
	quoteRE       = regexp.MustCompile(`(?m)^[ \t]*(?:>[ \t]?)+`)
	ruleRE        = regexp.MustCompile(`(?m)^[ \t]*(?:-[ \t]*){3,}$|^[ \t]*(?:\*[ \t]*){3,}$|^[ \t]*(?:_[ \t]*){3,}$`)
	imageRE       = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	linkRE        = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
	boldStarRE    = regexp.MustCompile(`\*\*([^*\n]+)\*\*`)
	boldUnderRE   = regexp.MustCompile(`__([^_\n]+)__`)
	strikeRE      = regexp.MustCompile(`~~([^~\n]+)~~`)
	italicStarRE  = regexp.MustCompile(`\*([^*\n]+)\*`)
	italicUnderRE = regexp.MustCompile(`\b_([^_\n]+)_\b`)
	codeRE        = regexp.MustCompile("`([^`\\n]+)`")
	bulletRE      = regexp.MustCompile(`(?m)^([ \t]*)[*+][ \t]+`)
	spacesRE      = regexp.MustCompile(`[ \t]+`)
	blankLinesRE  = regexp.MustCompile(`\n{3,}`)
)

// stripHTML removes scripts, styles, comments and all HTML tags, keeping
// readable text and turning block elements and list items into lines.
func stripHTML(s string) string {
	s = scriptStyleRE.ReplaceAllString(s, "")
	s = unclosedScriptStyleRE.ReplaceAllString(s, "")
	s = commentRE.ReplaceAllString(s, "")
	s = brRE.ReplaceAllString(s, "\n")
	s = liOpenRE.ReplaceAllString(s, "\n- ")
	s = liCloseRE.ReplaceAllString(s, "\n")
	s = blockTagRE.ReplaceAllString(s, "\n")
	s = tagRE.ReplaceAllString(s, "")
	s = strayTagRE.ReplaceAllString(s, "")
	return s
}

// markdownToText removes Markdown markers while keeping the wording, line
// breaks and list dashes.
func markdownToText(s string) string {
	s = fenceRE.ReplaceAllString(s, "")
	s = headingRE.ReplaceAllString(s, "")
	s = headingTailRE.ReplaceAllString(s, "")
	s = quoteRE.ReplaceAllString(s, "")
	s = ruleRE.ReplaceAllString(s, "")
	s = imageRE.ReplaceAllString(s, "$1")
	s = linkRE.ReplaceAllString(s, "$1 ($2)")
	s = boldStarRE.ReplaceAllString(s, "$1")
	s = boldUnderRE.ReplaceAllString(s, "$1")
	s = strikeRE.ReplaceAllString(s, "$1")
	s = italicStarRE.ReplaceAllString(s, "$1")
	s = italicUnderRE.ReplaceAllString(s, "$1")
	s = codeRE.ReplaceAllString(s, "$1")
	s = bulletRE.ReplaceAllString(s, "$1- ")
	return s
}

// SanitizeNotes turns a release body (Markdown and/or HTML) into clean plain
// text. It never returns HTML tags, script or style content.
func SanitizeNotes(raw string) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = stripHTML(s)
	// Decode entities until stable (including double-encoded &amp;lt;).
	for i := 0; i < 4; i++ {
		next := html.UnescapeString(s)
		if next == s {
			break
		}
		s = next
	}
	// Decoding entities can reveal markup (for example &lt;script&gt;);
	// strip again so only plain text remains.
	s = stripHTML(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = markdownToText(s)
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSpace(spacesRE.ReplaceAllString(line, " "))
	}
	s = strings.Join(lines, "\n")
	s = blankLinesRE.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}
