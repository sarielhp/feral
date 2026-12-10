package terminal

import (
	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

// The width of text on a terminal is in cells, not bytes and not runes:
// "Žužić" is 5 cells and 8 bytes (11 when its carons are combining marks),
// "日本" is 4 cells and 2 runes, and an emoji joined by U+200D is 2 cells and
// 3 runes. Text that is cut or padded to a column is measured here, with
// go-runewidth -- the measure the TUI's screen tests hold every pane to -- so
// a listing lines up and a cut never falls inside a character.
//
// These take plain text. A string holding escape sequences (colour, OSC 8
// links) is measured by its escapes too; style it after fitting it.

// Ellipsis marks text that was cut; it is one cell wide.
const Ellipsis = "…"

// Cells is the width of s in terminal cells.
func Cells(s string) int {
	return runewidth.StringWidth(s)
}

// Truncate is s cut to at most width cells, ending in Ellipsis when it was
// cut; s itself when it fits, and "" for a width below 1.
func Truncate(s string, width int) string {
	if width < 1 {
		return ""
	}
	return runewidth.Truncate(s, width, Ellipsis)
}

// TruncateLeft is s cut from the front to at most width cells, starting with
// Ellipsis when it was cut: the end of a path is the part worth keeping.
func TruncateLeft(s string, width int) string {
	if width < 1 {
		return ""
	}
	w := Cells(s)
	if w <= width {
		return s
	}
	// Whole characters are dropped from the front until the rest and the mark
	// fit; runewidth.TruncateLeft fills a half-dropped wide one with a space.
	// The rest is measured whole each time: summed one character at a time,
	// Devanagari's conjuncts and vowel signs come out wider than the string.
	rest := s
	for rest != "" && w+Cells(Ellipsis) > width {
		_, rest, _, _ = uniseg.FirstGraphemeClusterInString(rest, -1)
		w = Cells(rest)
	}
	return Ellipsis + rest
}

// Pad is s followed by spaces to width cells; s when it is already as wide.
func Pad(s string, width int) string {
	return runewidth.FillRight(s, width)
}

// Fit is s cut (Truncate) or padded (Pad) to exactly width cells: one column
// of a listing. A cell a wide character could not fill is padded too.
func Fit(s string, width int) string {
	return Pad(Truncate(s, width), width)
}

// Cut splits s where its first width cells end, never inside a character:
// head+rest is s, and head is at most width cells -- except that a first
// character wider than width goes to head alone, so a caller wrapping s
// always advances.
func Cut(s string, width int) (head, rest string) {
	head = runewidth.Truncate(s, max(width, 0), "")
	if head == "" && s != "" {
		head, _, _, _ = uniseg.FirstGraphemeClusterInString(s, -1)
	}
	return head, s[len(head):]
}

// CutLeft splits s where its last width cells begin, dropping whole
// characters from the front: dropped+rest is s, and rest is at most width
// cells. Unlike TruncateLeft it adds no Ellipsis, for callers that cut a
// cell to width without marking the cut. The rest is measured whole each
// time, as in TruncateLeft: summed one character at a time, Devanagari's
// conjuncts and vowel signs come out wider than the string.
func CutLeft(s string, width int) (dropped, rest string) {
	rest = s
	for rest != "" && Cells(rest) > width {
		_, rest, _, _ = uniseg.FirstGraphemeClusterInString(rest, -1)
	}
	return s[:len(s)-len(rest)], rest
}
