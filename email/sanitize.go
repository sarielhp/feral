package email

import (
	"strings"
	"unicode"
)

// SanitizeLine makes sender-controlled text safe to draw on one terminal
// line: escape sequences are stripped whole, explicit bidi
// embedding/override/isolate controls are removed, and every remaining
// control character (tab, CR, LF) becomes a space, so no control can move
// the cursor, start a new line, or reorder the text around it. Letters of
// every script, Hebrew and Arabic included, pass through unchanged.
//
// C1 controls (U+0080-U+009F) become a space before the escape stripping
// runs: StripEscapeSequences deletes them outright, which would join the
// words around one ("a\u009bb" read "ab"), while a line's contract --
// OneLine's, before this function existed -- is that every control is a
// space. An ESC sequence is not a C1 control and is still stripped whole.
func SanitizeLine(s string) string {
	s = c1ControlsToSpace(s)
	s = StripEscapeSequences(s)
	s = stripExplicitBidiControls(s)
	return controlsToSpace(s)
}

// SanitizeText makes sender-controlled text safe to draw over several
// terminal lines: escape sequences are stripped whole and explicit bidi
// controls removed, CR is dropped (a lone CR would return the cursor and
// draw over the line), and LF and TAB -- the line structure the display
// itself works in -- are kept.
func SanitizeText(s string) string {
	s = StripEscapeSequences(s)
	s = stripExplicitBidiControls(s)
	return strings.ReplaceAll(s, "\r", "")
}

// isExplicitBidiControl reports whether r is an explicit bidi embedding,
// override or isolate control (U+202A-U+202E, U+2066-U+2069): invisible
// formatting characters that reorder the text around them on any terminal
// that applies the bidirectional algorithm, and that feral has already
// accounted for -- or never needed -- by the time a line is drawn.
func isExplicitBidiControl(r rune) bool {
	return (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069')
}

func stripExplicitBidiControls(s string) string {
	if !hasExplicitBidiControl(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isExplicitBidiControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func hasExplicitBidiControl(s string) bool {
	for _, r := range s {
		if isExplicitBidiControl(r) {
			return true
		}
	}
	return false
}

func c1ControlsToSpace(s string) string {
	if !hasC1Control(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r >= 0x80 && r <= 0x9f {
			return ' '
		}
		return r
	}, s)
}

func hasC1Control(s string) bool {
	for _, r := range s {
		if r >= 0x80 && r <= 0x9f {
			return true
		}
	}
	return false
}

func controlsToSpace(s string) string {
	if !hasControlRune(s) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
