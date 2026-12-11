package app

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/fatih/color"
	"github.com/sarielhp/feral/terminal"
)

func TestFprintError(t *testing.T) {
	var buf bytes.Buffer
	err := errors.New("something went wrong")
	FprintError(&buf, err)

	output := buf.String()
	if !strings.Contains(output, "──────────") {
		t.Errorf("expected separator in output, got: %q", output)
	}
	if !strings.Contains(output, "Error:") {
		t.Errorf("expected Error: in output, got: %q", output)
	}
	if !strings.Contains(output, "something went wrong") {
		t.Errorf("expected error message in output, got: %q", output)
	}
}

func TestFprintError_Nil(t *testing.T) {
	var buf bytes.Buffer
	FprintError(&buf, nil)
	if buf.Len() != 0 {
		t.Errorf("expected empty output for nil error, got: %q", buf.String())
	}
}

func TestFprintErrorf(t *testing.T) {
	var buf bytes.Buffer
	FprintErrorf(&buf, "failed with code %d", 404)

	output := buf.String()
	if !strings.Contains(output, "failed with code 404") {
		t.Errorf("expected formatted message in output, got: %q", output)
	}
}

var ansiCodes = regexp.MustCompile("\x1b\\[[0-9;]*m")

// errorOutputLines is out without its colour codes, one entry per line: the
// leading blank line, the separator, then the message lines.
func errorOutputLines(t *testing.T, out string) []string {
	t.Helper()
	plain := ansiCodes.ReplaceAllString(out, "")
	return strings.Split(strings.TrimSuffix(plain, "\n"), "\n")
}

func TestFprintErrorMessageWidth_WrapsByWords(t *testing.T) {
	msg := `"pank" is not an alias, a contact's name or an email address (feral contacts lookup pank searches the contacts)`
	for _, width := range []int{40, 80} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			var buf bytes.Buffer
			FprintErrorMessageWidth(&buf, msg, width)
			lines := errorOutputLines(t, buf.String())
			if len(lines) < 4 {
				t.Fatalf("width %d: got %d lines, want a wrapped message: %q", width, len(lines), lines)
			}
			if got, want := terminal.Cells(lines[1]), min(70, width); got != want {
				t.Errorf("separator is %d cells, want %d", got, want)
			}
			for _, line := range lines {
				if terminal.Cells(line) > width {
					t.Errorf("width %d: line %q is %d cells", width, line, terminal.Cells(line))
				}
			}
			for _, line := range lines[3:] {
				if !strings.HasPrefix(line, strings.Repeat(" ", 7)) {
					t.Errorf("width %d: continuation %q is not indented by 7", width, line)
				}
			}
			// No word is split: the message lines hold the words whole.
			got := strings.Fields(strings.Join(lines[2:], " "))
			if want := strings.Fields("Error: " + msg); !slices.Equal(got, want) {
				t.Errorf("width %d: words wrapped as %q, want %q", width, got, want)
			}
		})
	}
}

func TestFprintErrorMessageWidth_LongWordStaysWhole(t *testing.T) {
	path := "/" + strings.Repeat("a", 59)
	var buf bytes.Buffer
	FprintErrorMessageWidth(&buf, "cannot read "+path+" today", 40)
	lines := errorOutputLines(t, buf.String())
	if want := strings.Repeat(" ", 7) + path; !slices.Contains(lines, want) {
		t.Errorf("lines %q do not hold the 60-cell path whole on its own line %q", lines, want)
	}
}

func TestFprintErrorMessageWidth_ExplicitNewlineIsIndented(t *testing.T) {
	var buf bytes.Buffer
	FprintErrorMessageWidth(&buf, "first line\nsecond line follows", 80)
	lines := errorOutputLines(t, buf.String())
	if want := strings.Repeat(" ", 7) + "second line follows"; !slices.Contains(lines, want) {
		t.Errorf("lines %q do not hold the indented second line %q", lines, want)
	}
}

func TestFprintErrorMessageWidth_UnwrappedOutputUnchanged(t *testing.T) {
	msg := `"pank" is not an alias, a contact's name or an email address (feral contacts lookup pank searches the contacts)`
	want := "\n" + strings.Repeat("─", 70) + "\n" + ColorBoldRed.Sprint("Error:") + " " + msg + "\n"

	var byWidth bytes.Buffer
	FprintErrorMessageWidth(&byWidth, msg, 0)
	if byWidth.String() != want {
		t.Errorf("width 0 output = %q, want %q", byWidth.String(), want)
	}

	// A bytes.Buffer is not a terminal, so FprintErrorMessage does not wrap.
	var byDefault bytes.Buffer
	FprintErrorMessage(&byDefault, msg)
	if byDefault.String() != want {
		t.Errorf("non-terminal output = %q, want %q", byDefault.String(), want)
	}
}

// TestFprintErrorMessageWidth_ColorsQuotedNames: on a terminal-width
// print, each double-quoted name -- the typed text and the suggested
// alias -- is drawn in bold cyan, the sentence around it is not, and a
// quote split across a wrap is coloured on both lines.
func TestFprintErrorMessageWidth_ColorsQuotedNames(t *testing.T) {
	saved := color.NoColor
	color.NoColor = false
	t.Cleanup(func() { color.NoColor = saved })
	var buf bytes.Buffer
	FprintErrorMessageWidth(&buf, "\"pank\" is not an alias.\nDid you mean the alias \"pankaj\" (Pankaj Example <pankaj@x.example>)?", 80)
	out := buf.String()
	for _, name := range []string{`"pank"`, `"pankaj"`} {
		if !strings.Contains(out, ColorBoldCyan.Sprint(name)) {
			t.Errorf("%s is not in bold cyan:\n%q", name, out)
		}
	}
	if strings.Contains(out, ColorBoldCyan.Sprint(" is not an alias.")) {
		t.Errorf("text outside the quotes is coloured:\n%q", out)
	}
	lines := colorQuoted([]string{`a "two`, `words" b`})
	if lines[0] != "a "+ColorBoldCyan.Sprint(`"two`) || lines[1] != ColorBoldCyan.Sprint(`words"`)+" b" {
		t.Errorf("a quote split across lines is not coloured on both: %q", lines)
	}
	if odd := colorQuoted([]string{`a "b`}); odd[0] != `a "b` {
		t.Errorf("an unbalanced quote was coloured: %q", odd)
	}
	var plain bytes.Buffer
	FprintErrorMessageWidth(&plain, `"pank" is not an alias.`, 0)
	if strings.Contains(plain.String(), "\x1b[36") {
		t.Errorf("unwrapped (non-terminal) output was coloured: %q", plain.String())
	}
}

// TestFprintErrorMessage_DropsUsagePrefix: a usage error prints without
// "usage error: " in front, on a terminal and to a pipe alike.
func TestFprintErrorMessage_DropsUsagePrefix(t *testing.T) {
	err := fmt.Errorf("%w: %q is not an alias", ErrUsage, "pank")
	for _, width := range []int{0, 80} {
		var buf bytes.Buffer
		FprintErrorMessageWidth(&buf, err.Error(), width)
		if strings.Contains(buf.String(), "usage error") {
			t.Errorf("width %d kept the prefix: %q", width, buf.String())
		}
		if !strings.Contains(buf.String(), "is not an alias") {
			t.Errorf("width %d lost the message: %q", width, buf.String())
		}
	}
}
