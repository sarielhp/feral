package app

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/sarielhp/feral/terminal"
	"golang.org/x/term"
)

// PrintError prints a formatted error message to os.Stderr with a separator line
// and "Error: " in bold red.
func PrintError(err error) {
	FprintError(os.Stderr, err)
}

// PrintErrorf formats and prints an error message to os.Stderr with a separator line
// and "Error: " in bold red.
func PrintErrorf(format string, args ...any) {
	FprintErrorf(os.Stderr, format, args...)
}

// FprintError prints a separator line and formatted red "Error: " message to w.
func FprintError(w io.Writer, err error) {
	if err == nil {
		return
	}
	FprintErrorMessage(w, err.Error())
}

// FprintErrorf formats and prints a separator line and red "Error: " message to w.
func FprintErrorf(w io.Writer, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	FprintErrorMessage(w, msg)
}

// errorPrefixCells is the width of "Error: ", the indent every
// continuation line of a wrapped error aligns under.
const errorPrefixCells = 7

// FprintErrorMessage prints the separator line and red "Error: " followed by msg to w.
// When w is a terminal the message wraps by words to the terminal's width,
// never wider than 100 cells; any other writer gets msg on one line, as
// before, so scripts and logs keep one line per error.
func FprintErrorMessage(w io.Writer, msg string) {
	FprintErrorMessageWidth(w, msg, terminalErrorWidth(w))
}

// terminalErrorWidth is the width to wrap an error written to w at, or 0
// when w is not a terminal and must not wrap.
func terminalErrorWidth(w io.Writer) int {
	file, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return 0
	}
	width, _, err := term.GetSize(int(file.Fd()))
	if err != nil || width <= 0 {
		return 80
	}
	return min(width, 100)
}

// FprintErrorMessageWidth is FprintErrorMessage at an explicit width:
// width <= 0 prints exactly as unwrapped, and a positive width wraps msg
// by words to that many cells, breaking only at spaces so no word -- a
// path, a URL -- is ever split. Continuation lines, and lines a "\n" in
// msg starts, are indented by the width of "Error: ", and the separator
// is min(70, width) cells wide.
func FprintErrorMessageWidth(w io.Writer, msg string, width int) {
	cleanMsg := strings.TrimPrefix(msg, "Error: ")
	cleanMsg = strings.TrimPrefix(cleanMsg, "error: ")
	// The exit status (2) already says the command line was wrong; the
	// sentinel's text in front of every such message only repeats "Error:".
	cleanMsg = strings.TrimPrefix(cleanMsg, ErrUsage.Error()+": ")
	if width <= 0 {
		sep := strings.Repeat("─", 70)
		fmt.Fprintf(w, "\n%s\n%s %s\n", sep, ColorBoldRed.Sprint("Error:"), cleanMsg)
		return
	}
	fmt.Fprintf(w, "\n%s\n", strings.Repeat("─", min(70, width)))
	lines := colorQuoted(wrapErrorMessage(cleanMsg, width))
	fmt.Fprintf(w, "%s %s\n", ColorBoldRed.Sprint("Error:"), lines[0])
	indent := strings.Repeat(" ", errorPrefixCells)
	for _, line := range lines[1:] {
		fmt.Fprintf(w, "%s%s\n", indent, line)
	}
}

// wrapErrorMessage breaks msg into lines of at most width cells once the
// "Error: " prefix is counted; an explicit "\n" starts a new line. A word
// longer than the room goes on its own line whole, over the width.
func wrapErrorMessage(msg string, width int) []string {
	room := width - errorPrefixCells
	var lines []string
	for _, paragraph := range strings.Split(msg, "\n") {
		lines = append(lines, wrapErrorParagraph(paragraph, room)...)
	}
	return lines
}

func wrapErrorParagraph(paragraph string, room int) []string {
	words := strings.Fields(paragraph)
	if len(words) == 0 {
		return []string{""}
	}
	lines := make([]string, 0, len(words))
	current := words[0]
	currentWidth := terminal.Cells(current)
	for _, word := range words[1:] {
		wordWidth := terminal.Cells(word)
		if currentWidth+1+wordWidth > room {
			lines = append(lines, current)
			current, currentWidth = word, wordWidth
			continue
		}
		current += " " + word
		currentWidth += 1 + wordWidth
	}
	return append(lines, current)
}

// colorQuoted draws every double-quoted name in lines -- an alias, a
// folder, an account, what the user typed -- in bold cyan, quotes
// included, so the names stand out from the sentence around them. A quote
// may open on one line and close on the next, after wrapping. It runs
// only on wrapped (terminal) output, after the wrap, so the escapes are
// never measured; an odd number of quotes leaves the lines as they are.
func colorQuoted(lines []string) []string {
	if strings.Count(strings.Join(lines, ""), "\"")%2 != 0 {
		return lines
	}
	out := make([]string, len(lines))
	inQuote := false
	for i, line := range lines {
		var b strings.Builder
		var run strings.Builder
		flush := func() {
			if run.Len() == 0 {
				return
			}
			if inQuote {
				b.WriteString(ColorBoldCyan.Sprint(run.String()))
			} else {
				b.WriteString(run.String())
			}
			run.Reset()
		}
		for _, r := range line {
			if r != '"' {
				run.WriteRune(r)
				continue
			}
			if inQuote {
				run.WriteRune(r)
				flush()
				inQuote = false
				continue
			}
			flush()
			inQuote = true
			run.WriteRune(r)
		}
		flush()
		out[i] = b.String()
	}
	return out
}
