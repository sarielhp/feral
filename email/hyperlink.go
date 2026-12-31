package email

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"
)

var (
	// StripEscapeSequences originally covered only plain SGR colour codes
	// and the app's own OSC8 hyperlink shape. Neither is the actual
	// escape-sequence grammar, which matters once this function's job is
	// keeping attacker-controlled email content (Subject, From, body text,
	// attachment filenames) from manipulating the terminal, not just
	// computing display width for wrapping.
	//
	// cscRegex matches a full CSI (Control Sequence Introducer) sequence per
	// ECMA-48: ESC [, parameter bytes 0x30-0x3F, intermediate bytes
	// 0x20-0x2F, one final byte 0x40-0x7E. The old ansiRegex's
	// "[0-9;]*[a-zA-Z]" was narrower than this -- it did not match a
	// private-mode sequence like the cursor-hide "\x1b[?25l", since '?'
	// falls outside "[0-9;]".
	cscRegex = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	// oscAnyRegex matches any OSC (Operating System Command) sequence, not
	// only the OSC8 hyperlink form: ESC ] ... terminated by BEL or ST
	// (ESC \). This also covers OSC 52 (clipboard write) and OSC 0/1/2
	// (window/tab title).
	oscAnyRegex = regexp.MustCompile(`\x1b\][^\x07\x1b]*(\x07|\x1b\\)`)
	// otherEscRegex matches the two-character escapes that are neither CSI
	// nor OSC (cursor save/restore, RIS full reset, and similar).
	otherEscRegex = regexp.MustCompile(`\x1b[0-9A-Za-z=><]`)
	// controlCharsRegex matches remaining C0 control bytes and DEL --
	// backspace, BEL, and the like sent on their own, outside any escape
	// sequence -- excluding tab, newline and carriage return, which are
	// legitimate in displayed text -- and the C1 controls U+0080..U+009F,
	// which xterm and others take in UTF-8 as CSI (U+009B), OSC (U+009D),
	// DCS and ST: the 7-bit forms above were stripped while these reached
	// the screen from any subject, name or Latin-1 body (0x9B decodes to
	// U+009B).
	controlCharsRegex = regexp.MustCompile(`[\x00-\x08\x0b\x0c\x0e-\x1f\x7f\x{80}-\x{9f}]`)
)

// SupportsOSC8Hyperlinks checks whether the current terminal emulator supports OSC 8 hyperlinks.
func SupportsOSC8Hyperlinks() bool {
	if vte := os.Getenv("VTE_VERSION"); vte != "" {
		if ver, err := strconv.Atoi(vte); err == nil && ver >= 5000 {
			return true
		}
	}
	termProg := strings.ToLower(os.Getenv("TERM_PROGRAM"))
	switch termProg {
	case "iterm.app", "vscode", "wezterm", "ghostty", "warp", "hyper", "alacritty", "contour":
		return true
	}
	if os.Getenv("WT_SESSION") != "" || os.Getenv("KITTY_WINDOW_ID") != "" {
		return true
	}
	term := strings.ToLower(os.Getenv("TERM"))
	if strings.Contains(term, "kitty") || strings.Contains(term, "alacritty") || strings.Contains(term, "wezterm") {
		return true
	}
	return false
}

// FormatOSC8Link formats a URL and display text as an OSC 8 terminal hyperlink:
// \x1b]8;;TargetURL\x1b\DisplayText\x1b]8;;\x1b\
func FormatOSC8Link(targetURL, displayText string) string {
	return "\x1b]8;;" + targetURL + "\x1b\\" + displayText + "\x1b]8;;\x1b\\"
}

// StripEscapeSequences removes OSC 8 and ANSI escape sequences from a string.
func StripEscapeSequences(s string) string {
	if !hasControlByte(s) {
		return s
	}
	// Invalid UTF-8 first becomes U+FFFD: removing a control between two
	// stray bytes would otherwise join them -- "\xc2\x03\x8d" became the
	// C1 control U+008D once the \x03 was gone (found by fuzzing).
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = oscAnyRegex.ReplaceAllString(s, "")
	s = cscRegex.ReplaceAllString(s, "")
	s = otherEscRegex.ReplaceAllString(s, "")
	s = controlCharsRegex.ReplaceAllString(s, "")
	return s
}

// hasControlByte reports whether s holds a byte StripEscapeSequences would
// act on: every escape sequence starts with ESC, itself a C0 control, so a
// string with no C0 control other than tab, newline and carriage return, no
// DEL and no C1 control (UTF-8 0xC2 0x80..0x9F) has nothing to strip. It keeps the common case free of regexes for
// callers that format a sender per row or per sort comparison.
func hasControlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 0x7f || (c < 0x20 && c != '\t' && c != '\n' && c != '\r') {
			return true
		}
		if c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			return true
		}
	}
	return false
}

// VisibleStringWidth calculates visual display width ignoring OSC 8 and ANSI escape sequences.
func VisibleStringWidth(s string) int {
	clean := StripEscapeSequences(s)
	return runewidth.StringWidth(clean)
}

var linkOrOSC8Regex = regexp.MustCompile(`(\x1b\]8;;[^\x1b\x07]*(?:\x1b\\|\x07).*?\x1b\]8;;(?:\x1b\\|\x07))|(https?://[^\s<>"'\)\]}]+)`)

var osc8LinkPartsRegex = regexp.MustCompile(`^\x1b\]8;;([^\x1b\x07]*)(?:\x1b\\|\x07)(.*?)\x1b\]8;;(?:\x1b\\|\x07)$`)

func cleanTrailingPunct(raw string) (string, string) {
	cut := len(raw)
	for cut > 0 {
		last := raw[cut-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' {
			cut--
			continue
		}
		break
	}
	return raw[:cut], raw[cut:]
}

// EmbedOSC8Hyperlinks scans text for URLs and converts them to OSC 8 hyperlinks
// if the terminal supports them.
func EmbedOSC8Hyperlinks(text string) string {
	if !SupportsOSC8Hyperlinks() {
		return text
	}
	return EmbedOSC8HyperlinksAlways(text)
}

// EmbedOSC8HyperlinksAlways converts raw URLs in text into OSC 8 hyperlinks
// unconditionally, and draws each Markdown reference link over its label.
func EmbedOSC8HyperlinksAlways(text string) string {
	text = embedReferenceLinks(text)
	return linkOrOSC8Regex.ReplaceAllStringFunc(text, func(m string) string {
		if strings.HasPrefix(m, "\x1b]8;;") {
			return m
		}
		cleanURL, punct := cleanTrailingPunct(m)
		if cleanURL == "" {
			return m
		}
		return FormatOSC8Link(cleanURL, cleanURL) + punct
	})
}

// EmbedCompactOSC8Hyperlinks shortens the visible URL in place while keeping
// its complete target. Descriptive link labels and unsupported terminals keep
// their original text, so shortening never removes the only usable destination.
func EmbedCompactOSC8Hyperlinks(text string, maxWidth int) string {
	if maxWidth < 4 || !SupportsOSC8Hyperlinks() {
		return text
	}
	matches := linkOrOSC8Regex.FindAllStringIndex(text, -1)
	if matches == nil {
		return text
	}
	var sb strings.Builder
	last := 0
	for _, m := range matches {
		start, end := m[0], m[1]
		sb.WriteString(text[last:start])
		bracketed := start > 0 && end < len(text) && text[start-1] == '<' && text[end] == '>'
		sb.WriteString(compactOSC8Link(text[start:end], maxWidth, bracketed))
		last = end
	}
	sb.WriteString(text[last:])
	return sb.String()
}

// compactOSC8Link shortens one URL or compact OSC8 link to at most maxWidth
// cells; an angle-bracketed URL reserves two cells for its "<" and ">",
// which sit outside the match.
func compactOSC8Link(link string, maxWidth int, bracketed bool) string {
	budget := maxWidth
	if bracketed && budget > 4 {
		budget -= 2
	}
	target, punct := cleanTrailingPunct(link)
	if strings.HasPrefix(link, "\x1b]8;;") {
		parts := osc8LinkPartsRegex.FindStringSubmatch(link)
		if len(parts) != 3 || parts[1] != parts[2] {
			return link
		}
		target, punct = parts[1], ""
	}
	if target == "" {
		return link
	}
	display := target
	if VisibleStringWidth(display) > budget {
		display = truncateWord(display, budget-3) + "..."
	}
	return FormatOSC8Link(target, display) + punct
}

var (
	// referenceDefRegex matches a Markdown link-reference definition as
	// labelLinks writes one: `[1]: https://example.com "Sign in"`, the title
	// optional.
	referenceDefRegex = regexp.MustCompile(`(?m)^\[(\d+)\]: (\S+)(?: "[^"\n]*")?$`)
	// referenceLinkRegex matches a Markdown reference link, "[Sign in][1]".
	referenceLinkRegex = regexp.MustCompile(`\[([^\[\]\n]{1,300})\]\[(\d+)\]`)
)

// embedReferenceLinks draws each reference link whose number has a definition
// as an OSC 8 hyperlink over its label, leaving the definitions for the bare
// URL pass. The label is underlined, so it reads as a link whether or not
// the terminal marks hyperlinks, and keeps its number, so a reader can still
// find it in the References list.
func embedReferenceLinks(text string) string {
	targets := map[string]string{}
	for _, def := range referenceDefRegex.FindAllStringSubmatch(text, -1) {
		targets[def[1]] = def[2]
	}
	if len(targets) == 0 {
		return text
	}
	return referenceLinkRegex.ReplaceAllStringFunc(text, func(link string) string {
		parts := referenceLinkRegex.FindStringSubmatch(link)
		target, ok := targets[parts[2]]
		if !ok {
			return link
		}
		return formatLabeledLink(target, parts[1], parts[2])
	})
}

// formatLabeledLink links each word of the label on its own: the wrappers
// never split a word that carries an escape, but do break a line between
// words, and a hyperlink broken across lines is one the click handler cannot
// see the end of.
func formatLabeledLink(target, label, number string) string {
	words := strings.Fields(label)
	var sb strings.Builder
	for i, word := range words {
		if i > 0 {
			sb.WriteByte(' ')
		}
		display := "\x1b[4m" + word + "\x1b[24m"
		if i == len(words)-1 {
			display += "[" + number + "]"
		}
		sb.WriteString(FormatOSC8Link(target, display))
	}
	return sb.String()
}
