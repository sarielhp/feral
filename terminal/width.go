package terminal

import (
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/rivo/uniseg"
)

// The width of text on a terminal is in cells, not bytes and not runes:
// "Žužić" is 5 cells and 8 bytes (11 when its carons are combining marks),
// "日本" is 4 cells and 2 runes, an emoji joined by U+200D is 2 cells and
// 3 runes, and "⚠️" (U+26A0 followed by VS16 U+FE0F) is 2 cells, because
// VS16 asks for emoji presentation. Text that is cut or padded to a column
// is measured here -- the measure terminals and lipgloss use -- so a listing
// lines up and a cut never falls inside a character.
//
// These take plain text. A string holding escape sequences (colour, OSC 8
// links) is measured by its escapes too; style it after fitting it.

// Ellipsis marks text that was cut; it is one cell wide.
const Ellipsis = "…"

// Cells is the width of s in terminal cells. A character followed by VS16
// (U+FE0F, emoji presentation) is 2 cells; go-runewidth alone counts "⚠️"
// as 1, which made a cut banner lose its ellipsis when lipgloss drew it.
func Cells(s string) int {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return runewidth.StringWidth(s)
	}
	total := 0
	for rest := s; rest != ""; {
		var cluster string
		cluster, rest, _, _ = uniseg.FirstGraphemeClusterInString(rest, -1)
		total += clusterCells(cluster)
	}
	return total
}

// clusterCells is one grapheme cluster's width: go-runewidth's measure,
// raised to 2 when the cluster ends in VS16 (emoji presentation).
func clusterCells(cluster string) int {
	w := runewidth.StringWidth(cluster)
	if w < 2 && strings.ContainsRune(cluster, '\uFE0F') && cluster != "\uFE0F" {
		return 2
	}
	return w
}

// Truncate is s cut to at most width cells, ending in Ellipsis when it was
// cut; s itself when it fits, and "" for a width below 1.
func Truncate(s string, width int) string {
	if width < 1 {
		return ""
	}
	if Cells(s) <= width {
		return s
	}
	return cutRight(s, width-Cells(Ellipsis)) + Ellipsis
}

// cutRight is the longest prefix of whole clusters of s fitting width cells,
// with no mark added: it stops before the first cluster that would overflow.
func cutRight(s string, width int) string {
	used := 0
	for rest := s; rest != ""; {
		cluster, next, _, _ := uniseg.FirstGraphemeClusterInString(rest, -1)
		w := clusterCells(cluster)
		if used+w > width {
			return s[:len(s)-len(rest)]
		}
		used += w
		rest = next
	}
	return s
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
	if w := Cells(s); w < width {
		return s + strings.Repeat(" ", width-w)
	}
	return s
}

// Fit is s cut (Truncate) or padded (Pad) to exactly width cells: one column
// of a listing. A cell a wide character could not fill is padded too.
func Fit(s string, width int) string {
	return Pad(Truncate(s, width), width)
}

// Cut splits s where its first width cells end, never inside a character:
// head+rest is s, and head is at most width cells -- except that a first
// character wider than width goes to head alone, so a caller wrapping s
// always advances. It measures at most width*MaxCellBytes bytes of s, never
// the whole rest -- a caller cutting a long text into lines would otherwise
// take time quadratic in its length -- so in text made mostly of zero-width
// marks head may end before width cells.
func Cut(s string, width int) (head, rest string) {
	head = cutRight(ClusterPrefix(s, max(width, 1)*MaxCellBytes), max(width, 0))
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

// MaxCellBytes bounds the bytes one cell of text takes, generously: a letter
// with combining marks or a joined emoji is well under it.
const MaxCellBytes = 16

// ClusterPrefix is the longest run of whole characters at the start of s
// within limit bytes -- at least one character -- found without walking
// past limit: the window a cut measures instead of the whole text.
func ClusterPrefix(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := 0
	for rest := s; rest != ""; {
		cluster, next, _, _ := uniseg.FirstGraphemeClusterInString(rest, -1)
		if end > 0 && end+len(cluster) > limit {
			break
		}
		end += len(cluster)
		rest = next
	}
	return s[:end]
}
