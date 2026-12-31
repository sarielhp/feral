package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
)

// The yes/no dialogs of the TUI share one box and one key rule: y/Y is yes,
// n/N/Esc/Enter is no, and any other key leaves the dialog open without
// reaching the screen beneath it. A mouse click on a hint is its key. The
// quit dialog also takes q/Q as yes, and the one-line help confirm cancels
// on any other key so typing can continue in help search.

// confirmSeverity is the dialog's accent color.
type confirmSeverity int

const (
	confirmNeutral confirmSeverity = iota
	confirmWarning
	confirmDestructive
)

// confirmBodyLine is one optional body line. bidi marks sender-controlled
// text: it is cut and wrapped in reading order and reordered line by line.
type confirmBodyLine struct {
	text string
	bidi bool
}

// confirmDialog is the shared boxed question: a title naming what and how
// many, optional body lines, and the hint row "[y] <Verb>    [n/Esc] Cancel".
type confirmDialog struct {
	title    string
	body     []confirmBodyLine
	verb     string
	severity confirmSeverity
}

const (
	confirmDialogMaxWidth = 60
	confirmDialogBg       = "#2b2b2b"
	confirmColorDestruct  = "#ff5555"
	confirmColorWarn      = "#ffaa00"
	confirmColorNeutral   = "#4a9e6e"
	confirmHintGap        = "    "
)

func (s confirmSeverity) color() string {
	switch s {
	case confirmDestructive:
		return confirmColorDestruct
	case confirmWarning:
		return confirmColorWarn
	default:
		return confirmColorNeutral
	}
}

// confirmKeyAnswer reports what a key means for a yes/no dialog.
type confirmKeyAnswer int

const (
	confirmKeyNone confirmKeyAnswer = iota
	confirmKeyYes
	confirmKeyNo
)

// confirmAnswer reads the shared y / n-Esc-Enter rule.
func confirmAnswer(k tea.KeyMsg) confirmKeyAnswer {
	return confirmAnswerString(k.String())
}

func confirmAnswerString(s string) confirmKeyAnswer {
	switch s {
	case "y", "Y":
		return confirmKeyYes
	case "n", "N", "esc", "enter":
		return confirmKeyNo
	}
	return confirmKeyNone
}

// confirmDialogWidth is the box's inner style width: min(60, terminal-4),
// leaving room for the border and never wider than the terminal.
func confirmDialogWidth(termWidth int) int {
	width := confirmDialogMaxWidth
	if termWidth > 0 {
		width = min(confirmDialogMaxWidth, max(1, termWidth-4))
		if width+2 > termWidth {
			width = max(1, termWidth-2)
		}
	}
	return width
}

// confirmDialogInner is the room for one content line inside the box.
func confirmDialogInner(termWidth int) int {
	return max(1, confirmDialogWidth(termWidth)-2)
}

// render draws the shared dialog as a box; callers place it over their
// screen. Content wider than the terminal is wrapped by words, and a body
// that would make the box taller than the screen loses lines from the end
// before the title or hints.
func (d confirmDialog) render(termWidth, termHeight int) string {
	width := confirmDialogWidth(termWidth)
	inner := max(1, width-2)
	title := wrapConfirmLines(d.title, inner, false)
	body := d.bodyLines(inner)
	hints := confirmHintLines(d.verb, d.severity == confirmDestructive, inner)

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(d.severity.color()))
	bodyStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#dddddd"))
	hintStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#aaaaaa"))
	titleLines := styleConfirmLines(title, titleStyle)
	bodyLines := styleConfirmLines(body, bodyStyle)
	hintLines := styleConfirmLines(hints, hintStyle)
	maxContent := 0
	if termHeight > 0 {
		maxContent = max(0, termHeight-4)
	}
	content := confirmContent(titleLines, bodyLines, hintLines, maxContent)
	return lipgloss.NewStyle().
		Background(lipgloss.Color(confirmDialogBg)).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(d.severity.color())).
		Padding(1, 1).
		Width(width).
		Render(strings.Join(content, "\n"))
}

func (d confirmDialog) bodyLines(width int) []string {
	var out []string
	for _, line := range d.body {
		out = append(out, wrapConfirmLines(line.text, width, line.bidi)...)
	}
	return out
}

func styleConfirmLines(lines []string, style lipgloss.Style) []string {
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = style.Render(line)
	}
	return out
}

// confirmContent assembles title, body and hints into the box's content
// lines, dropping body lines first when maxContent is smaller than needed.
func confirmContent(title, body, hints []string, maxContent int) []string {
	hasBody := len(body) > 0
	for maxContent > 0 && hasBody && confirmContentHeight(len(title), len(body), len(hints), true) > maxContent {
		body = body[:len(body)-1]
		hasBody = len(body) > 0
	}
	if maxContent > 0 && confirmContentHeight(len(title), len(body), len(hints), hasBody) > maxContent {
		out := append([]string{}, title...)
		out = append(out, body...)
		return append(out, hints...)
	}
	out := append([]string{}, title...)
	if hasBody {
		out = append(out, "")
		out = append(out, body...)
	}
	out = append(out, "")
	return append(out, hints...)
}

func confirmContentHeight(title, body, hints int, hasBody bool) int {
	h := title + hints + 1
	if hasBody {
		h += body + 1
	}
	return h
}

// wrapConfirmLines wraps each logical line to width cells by words; a word
// wider than the room is cut with terminal.Truncate. bidi reorders each
// finished line for display.
func wrapConfirmLines(text string, width int, bidi bool) []string {
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		lines := wrapConfirmLine(raw, max(1, width))
		for _, line := range lines {
			if bidi {
				line = email.BidiDisplay(line)
			}
			out = append(out, line)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func wrapConfirmLine(line string, width int) []string {
	if terminal.Cells(line) <= width {
		return []string{line}
	}
	var out []string
	cur := ""
	for _, word := range strings.Fields(line) {
		if terminal.Cells(word) > width {
			out, cur = appendLongConfirmWord(out, cur, word, width)
			continue
		}
		if cur == "" {
			cur = word
			continue
		}
		if terminal.Cells(cur)+1+terminal.Cells(word) <= width {
			cur += " " + word
			continue
		}
		out = append(out, cur)
		cur = word
	}
	if cur != "" {
		out = append(out, cur)
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

func appendLongConfirmWord(out []string, cur, word string, width int) ([]string, string) {
	if cur != "" {
		room := width - terminal.Cells(cur) - 1
		if room >= 1 {
			return append(out, cur+" "+terminal.Truncate(word, room)), ""
		}
		out = append(out, cur)
	}
	return append(out, terminal.Truncate(word, width)), ""
}

// confirmHintSegment is one marked hint label and the key it stands for.
type confirmHintSegment struct {
	label string
	key   string
	hints []string
}

// confirmHintLines lays out "[y] <Verb>    [n/Esc] Cancel", adding
// "Enter: cancel" to destructive dialogs only when it fits on the row.
func confirmHintLines(verb string, destructive bool, width int) []string {
	yes := confirmHintSegment{label: "[y] " + verb, key: "y", hints: []string{"y"}}
	no := confirmHintSegment{label: "[n/Esc] Cancel", key: "n", hints: []string{"n", "esc"}}
	segments := []confirmHintSegment{yes, no}
	if destructive {
		enter := confirmHintSegment{label: "Enter: cancel", key: "n", hints: []string{"enter"}}
		if confirmSegmentsWidth([]confirmHintSegment{yes, no, enter}, len(confirmHintGap)) <= width {
			segments = append(segments, enter)
		}
	}
	return confirmHintLayout(segments, width)
}

func confirmSegmentsWidth(segments []confirmHintSegment, gap int) int {
	width := 0
	for i, seg := range segments {
		if i > 0 {
			width += gap
		}
		width += terminal.Cells(seg.label)
	}
	return width
}

func confirmHintLayout(segments []confirmHintSegment, width int) []string {
	joined := ""
	for _, gap := range []int{len(confirmHintGap), 1} {
		if confirmSegmentsWidth(segments, gap) > width {
			continue
		}
		parts := make([]string, len(segments))
		for i, seg := range segments {
			parts[i] = confirmHintSegmentText(seg, width)
		}
		joined = strings.Join(parts, strings.Repeat(" ", gap))
		return []string{joined}
	}
	var lines []string
	for _, seg := range segments {
		lines = append(lines, confirmHintSegmentText(seg, width))
	}
	return lines
}

func confirmHintSegmentText(seg confirmHintSegment, width int) string {
	label := seg.label
	if terminal.Cells(label) > width {
		label = terminal.Truncate(label, width)
	}
	marked := label
	for _, hk := range seg.hints {
		marked = hintKeyZone(hk, marked)
	}
	return keyZone(seg.key, zoneDialog, marked)
}

// confirmPlace centres a rendered box on width by height cells, as the
// compose dialogs place themselves over their screen.
func confirmPlace(box string, width, height int) string {
	if width <= 0 || height <= 0 {
		return box
	}
	return lipgloss.NewStyle().
		Width(width).
		Height(height).
		Align(lipgloss.Center, lipgloss.Center).
		Render(box)
}
