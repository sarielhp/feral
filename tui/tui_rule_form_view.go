package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/sarielhp/feral/terminal"
)

// The drawing half of the make-a-rule-from-this-message form (K): the form
// box, its apply prompt, and the folder picker over it. Keys and the save
// live in tui_rule_form.go.

// renderRuleFolderDialog draws the picker: the tree the save dialog draws,
// over the dimmed base screen, with the form's own footer naming its keys.
func renderRuleFolderDialog(m *tuiModel) string {
	lines := m.saveFolderInfoLinesForRule()
	listing := m.saveFolderListingLines(max(3, m.height-14), saveFolderBoxWidth(m))
	lines = append(lines, listing...)
	lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color("#8888aa")).
		Render(" [Enter/F2] Use this folder | [/] Filter | [j/k] Move | [Esc] Back to the rule"))
	return lipgloss.NewStyle().
		Background(lipgloss.Color("#16162a")).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#55ffff")).
		Padding(0, 1).
		Width(saveFolderBoxWidth(m)).
		Render(strings.Join(lines, "\n"))
}

// saveFolderBoxWidth is the picker's box width, as the save dialog's is.
func saveFolderBoxWidth(m *tuiModel) int {
	w, _ := saveFolderBoxDimensions(m)
	return w
}

// saveFolderInfoLinesForRule is the picker's header: the folder under the
// cursor, or the one the form already names.
func (m *tuiModel) saveFolderInfoLinesForRule() []string {
	form := m.ruleForm
	header := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#55ffff")).Background(lipgloss.Color("#16162a"))
	path := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffd700")).Background(lipgloss.Color("#16162a"))
	lines := []string{header.Render(" 📁 FOLDER FOR THE RULE "), ""}
	target := ""
	if m.cursor >= 0 && m.cursor < len(m.entries) && m.entries[m.cursor].Node != nil {
		target = m.entries[m.cursor].Node.FullName
	}
	if target == "" {
		target = form.folder
	}
	lines = append(lines, path.Render(" Target Folder:  "+terminal.Truncate(target, max(4, saveFolderBoxWidth(m)-18))))
	lines = append(lines, m.saveFolderRuleLines(saveFolderBoxWidth(m))...)
	return lines
}

// renderRuleForm draws the form (or, after saving, the apply prompt) as a
// small box over the dimmed base screen. Every line is fitted to the box in
// terminal cells, sender text and all: the box never exceeds the screen.
func renderRuleForm(m *tuiModel) string {
	form := m.ruleForm
	if form == nil {
		return m.renderBaseScreen()
	}
	width := min(72, max(20, m.width-4))
	if m.width > 0 && width > m.width {
		width = m.width
	}
	inner := max(1, width-6) // border + padding
	var b strings.Builder
	title := "MAKE A RULE FROM THIS MESSAGE"
	b.WriteString(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffaa00")).
		Render(terminal.Truncate(title, inner)) + "\n\n")
	if form.applyPrompt {
		if form.refuseReadOnly {
			// Not asked, because the answer is already no: only the saved,
			// unapplied rule is shown.
			b.WriteString(strings.Join(ruleFormPlainLines("Rule saved; not applied (read-only)", inner, lipgloss.Color("#dddddd"), false), "\n") + "\n")
		} else {
			b.WriteString(strings.Join(ruleFormPlainLines(form.applyLine(), inner, lipgloss.Color("#dddddd"), false), "\n") + "\n\n")
			if form.refuseApply != "" {
				b.WriteString(strings.Join(ruleFormPlainLines(form.refuseApply, inner, lipgloss.Color("#ff5555"), false), "\n") + "\n")
			} else {
				b.WriteString(strings.Join(ruleFormPlainLines("Press y to apply it now, or any other key to leave it.", inner, lipgloss.Color("#888888"), false), "\n") + "\n")
			}
		}
	} else {
		b.WriteString(strings.Join(ruleFormFieldLines("Match on", form.matchLabel(), form.field == ruleFieldMatch, inner), "\n") + "\n")
		b.WriteString(strings.Join(ruleFormFieldLines("", form.textLabel(), form.field == ruleFieldText, inner), "\n") + "\n")
		b.WriteString(strings.Join(ruleFormFieldLines("Action", form.actionLabel(), form.field == ruleFieldAction, inner), "\n") + "\n")
		if form.action == ruleActionFolder {
			b.WriteString(strings.Join(ruleFormFieldLines("Folder", form.folderLabel(), form.field == ruleFieldFolder, inner), "\n") + "\n")
		}
		if form.deferLoad {
			b.WriteString(strings.Join(ruleFormPlainLines("Finding the archive folder…", inner, lipgloss.Color("#888888"), false), "\n") + "\n")
		}
		if form.err != "" {
			b.WriteString(strings.Join(ruleFormErrorLines(form.err, inner, lipgloss.Color("#ff5555"), false), "\n") + "\n")
		}
		footer := "[Tab] next field  [↑/↓] change  [Ctrl+G] pick folder  [Enter] save  [Esc] cancel"
		b.WriteString(strings.Join(ruleFormPlainLines(footer, inner, lipgloss.Color("#888888"), false), "\n") + "\n")
	}
	box := lipgloss.NewStyle().
		Background(lipgloss.Color("#16162a")).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#ffaa00")).
		Padding(1, 2).
		Width(width).
		Render(b.String())
	return renderDimmedOverlay(m.width, m.height, m.renderBaseScreen(), box)
}

// applyLine is the prompt after saving: "Apply to <folder> now? (y/N)".
func (f *ruleFormState) applyLine() string {
	return fmt.Sprintf("Apply to %s now? (y/N)", folderDisplayName(f.savedFolder))
}

// matchLabel is the match selector's value: "sender", "subject" or "list".
func (f *ruleFormState) matchLabel() string {
	switch f.kind {
	case ruleMatchSubject:
		return "subject"
	case ruleMatchList:
		return "list"
	default:
		return "sender"
	}
}

// textLabel is the match text as shown: the sender address, the subject
// prefix, or the List-Id. An empty field shows its placeholder, so the field
// is never blank.
func (f *ruleFormState) textLabel() string {
	if strings.TrimSpace(f.text) != "" {
		return f.text
	}
	switch f.kind {
	case ruleMatchSubject:
		return "(subject)"
	case ruleMatchList:
		return "(list ID)"
	default:
		return "(sender address)"
	}
}

// actionLabel is the action selector's value.
func (f *ruleFormState) actionLabel() string {
	if f.action == ruleActionArchive {
		return "archive"
	}
	return "file into folder"
}

// folderLabel is the folder field as shown: the name typed or picked, or its
// placeholder.
func (f *ruleFormState) folderLabel() string {
	if strings.TrimSpace(f.folder) != "" {
		return f.folder
	}
	return "(choose a folder)"
}

// ruleFormFieldLines draws one labelled field in inner cells, wrapping the
// value by words under its first line: the label and the start of the value
// stay on one line whenever they fit, and a value too long for the box
// continues indented to the value column instead of being cut. The focused
// field is marked and bold; the label column is fixed, so the values line
// up. An empty label (the match text) draws no colon of its own.
func ruleFormFieldLines(label, value string, focused bool, inner int) []string {
	const labelW = 10
	prefix := "  "
	if focused {
		prefix = " "
	}
	keyText := ""
	if label != "" {
		keyText = label + ":"
	}
	key := terminal.Pad(keyText, labelW)
	avail := max(1, inner-len(prefix)-labelW)
	if focused {
		avail-- // room for the cursor mark at the value's end
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("#dddddd"))
	if focused {
		style = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffffff"))
	}
	wrapped := wrapRuleText(value, avail)
	lines := make([]string, 0, len(wrapped))
	for i, part := range wrapped {
		text := part
		if focused && i == len(wrapped)-1 {
			text += "█"
		}
		if i == 0 {
			lines = append(lines, prefix+key+style.Render(text))
		} else {
			lines = append(lines, strings.Repeat(" ", len(prefix)+labelW)+style.Render(text))
		}
	}
	return lines
}

// ruleFormErrorLines draws the form's error, which names what failed
// before its first ": " ("archive folder: archive target folder not
// found on server (neither Archive nor All Mail exists here)").
// Continuation lines indent under the value's first column, as a
// field's do in ruleFormFieldLines, instead of flush under the label.
// An error with no short label before a colon is plain text, as before.
func ruleFormErrorLines(s string, inner int, color lipgloss.Color, bold bool) []string {
	label, value, ok := strings.Cut(s, ": ")
	if !ok || label == "" || terminal.Cells(label) > 24 {
		return ruleFormPlainLines(s, inner, color, bold)
	}
	head := "  " + label + ": "
	room := inner - terminal.Cells(head)
	if room < 12 {
		return ruleFormPlainLines(s, inner, color, bold)
	}
	style := lipgloss.NewStyle().Foreground(color)
	if bold {
		style = style.Bold(true)
	}
	indent := strings.Repeat(" ", terminal.Cells(head))
	var lines []string
	for i, part := range wrapRuleText(value, room) {
		if i == 0 {
			lines = append(lines, head+style.Render(part))
			continue
		}
		lines = append(lines, indent+style.Render(part))
	}
	return lines
}

// ruleFormPlainLines draws plain text in color, wrapped by words to the
// inner width instead of cut at it.
func ruleFormPlainLines(s string, inner int, color lipgloss.Color, bold bool) []string {
	style := lipgloss.NewStyle().Foreground(color)
	if bold {
		style = style.Bold(true)
	}
	lines := wrapRuleText(s, max(1, inner-2))
	for i := range lines {
		lines[i] = "  " + style.Render(lines[i])
	}
	return lines
}

// wrapRuleText wraps s by words to width cells, breaking a word wider than
// the line across lines whole characters at a time (terminal.Cut), so no
// line exceeds width and no text is lost. Whitespace between words is one
// space, as in every other wrapped line of the TUI.
func wrapRuleText(text string, width int) []string {
	width = max(1, width)
	words := strings.Fields(text)
	if len(words) == 0 {
		return []string{""}
	}
	var lines []string
	cur := ""
	place := func(piece string) {
		switch {
		case cur == "":
			cur = piece
		case terminal.Cells(cur)+1+terminal.Cells(piece) <= width:
			cur += " " + piece
		default:
			lines = append(lines, cur)
			cur = piece
		}
	}
	for _, word := range words {
		rest := word
		for terminal.Cells(rest) > width {
			head, tail := terminal.Cut(rest, width)
			place(head)
			rest = tail
		}
		place(rest)
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) == 0 {
		return []string{""}
	}
	return lines
}
