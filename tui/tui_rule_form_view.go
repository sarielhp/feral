package tui

import (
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

// renderRuleForm draws the form (or, after saving, the shared apply dialog)
// as a small box over the dimmed base screen. Every line is fitted to the
// box in terminal cells, sender text and all: the box never exceeds the
// screen. At small heights the vertical padding goes, the blank under the
// title goes, and the note is capped to two lines with an ellipsis, so the
// fields survive the crop.
func renderRuleForm(m *tuiModel) string {
	form := m.ruleForm
	if form == nil {
		return m.renderBaseScreen()
	}
	if form.applyPrompt && !form.refuseReadOnly {
		return renderRuleApplyDialog(m, form)
	}
	width := min(72, max(20, m.width-4))
	if m.width > 0 && width > m.width {
		width = m.width
	}
	inner := max(1, width-6) // border + padding
	padV := 1
	if m.height > 0 && m.height < 22 {
		padV = 0
	}
	lines := ruleFormContentLines(form, inner, padV == 0)
	if m.height > 0 {
		budget := max(1, m.height-2-2*padV)
		if len(lines) > budget {
			lines = lines[:budget]
		}
	}
	box := lipgloss.NewStyle().
		Background(lipgloss.Color("#16162a")).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#ffaa00")).
		Padding(padV, 2).
		Width(width).
		Render(strings.Join(lines, "\n"))
	return renderDimmedOverlay(m.width, m.height, m.renderBaseForOverlay(), box)
}

// ruleFormContentLines builds the form's body: the title, the fields (always
// kept), the deferred load or error note, and the footer. A read-only apply
// refusal shows only the saved, unapplied line. compact drops the blank under
// the title and caps the note to two lines.
func ruleFormContentLines(form *ruleFormState, inner int, compact bool) []string {
	title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffaa00")).
		Render(terminal.Truncate("MAKE A RULE FROM THIS MESSAGE", inner))
	lines := []string{title}
	if !compact {
		lines = append(lines, "")
	}
	if form.applyPrompt {
		return append(lines, ruleFormPlainLines("Rule saved; not applied (read-only)", inner, lipgloss.Color("#dddddd"), false)...)
	}
	lines = append(lines,
		ruleFormFieldLines("Match on", form.matchLabel(), form.field == ruleFieldMatch, inner)...)
	lines = append(lines,
		ruleFormFieldLines("", form.textLabel(), form.field == ruleFieldText, inner)...)
	lines = append(lines,
		ruleFormFieldLines("Action", form.actionLabel(), form.field == ruleFieldAction, inner)...)
	if form.action == ruleActionFolder {
		lines = append(lines,
			ruleFormFieldLines("Folder", form.folderLabel(), form.field == ruleFieldFolder, inner)...)
	}
	if form.deferLoad {
		lines = append(lines, ruleFormPlainLines("Finding the archive folder…", inner, lipgloss.Color("#888888"), false)...)
	}
	if form.err != "" {
		noteLines := 0
		if compact {
			noteLines = 2
		}
		lines = append(lines, ruleFormErrorLinesMax(form.err, inner, lipgloss.Color("#ff5555"), false, noteLines)...)
	}
	footer := "[Tab] next field  [↑/↓] change  [Ctrl+G] pick folder  [Enter] save  [Esc] cancel"
	lines = append(lines, ruleFormPlainLines(footer, inner, lipgloss.Color("#888888"), false)...)
	return lines
}

// renderRuleApplyDialog is the after-save "Apply to <folder> now?" question
// in the shared yes/no dialog.
func renderRuleApplyDialog(m *tuiModel, form *ruleFormState) string {
	d := confirmDialog{
		title:    "Apply to " + folderDisplayName(form.savedFolder) + " now?",
		verb:     "Apply",
		severity: confirmWarning,
	}
	if form.refuseApply != "" {
		d.body = []confirmBodyLine{{text: form.refuseApply}}
	}
	box := d.render(m.width, m.height)
	return renderDimmedOverlay(m.width, m.height, m.renderBaseForOverlay(), box)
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
	// The focus mark sits in the prefix column, so every field's label lines
	// up in the same column whether focused or not.
	prefix := "  "
	if focused {
		prefix = "▸ "
	}
	keyText := ""
	if label != "" {
		keyText = label + ":"
	}
	key := terminal.Pad(keyText, labelW)
	prefixW := terminal.Cells(prefix)
	avail := max(1, inner-prefixW-labelW)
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
			lines = append(lines, strings.Repeat(" ", prefixW+labelW)+style.Render(text))
		}
	}
	return lines
}

// ruleFormErrorLinesMax draws the form's error, which names what failed
// before its first ": " ("archive folder: archive target folder not
// found on server (neither Archive nor All Mail exists here)").
// Continuation lines indent under the value's first column, as a
// field's do in ruleFormFieldLines, instead of flush under the label.
// An error with no short label before a colon is plain text, as before.
// maxLines > 0 caps the drawn lines to that count, ending the last with an
// ellipsis.
func ruleFormErrorLinesMax(s string, inner int, color lipgloss.Color, bold bool, maxLines int) []string {
	label, value, ok := strings.Cut(s, ": ")
	if !ok || label == "" || terminal.Cells(label) > 24 {
		return ruleFormPlainLinesMax(s, inner, color, bold, maxLines)
	}
	head := "  " + label + ": "
	room := inner - terminal.Cells(head)
	if room < 12 {
		return ruleFormPlainLinesMax(s, inner, color, bold, maxLines)
	}
	style := lipgloss.NewStyle().Foreground(color)
	if bold {
		style = style.Bold(true)
	}
	indent := strings.Repeat(" ", terminal.Cells(head))
	parts := wrapRuleText(value, room)
	if maxLines > 0 && len(parts) > maxLines {
		parts = parts[:maxLines]
		prefix := indent
		if maxLines == 1 {
			prefix = head
		}
		avail := max(1, inner-terminal.Cells(prefix))
		parts[maxLines-1] = terminal.Truncate(parts[maxLines-1]+terminal.Ellipsis, avail)
	}
	lines := make([]string, 0, len(parts))
	for i, part := range parts {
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
	return ruleFormPlainLinesMax(s, inner, color, bold, 0)
}

// ruleFormPlainLinesMax is ruleFormPlainLines with an optional cap on the
// number of lines, marking a cut with an ellipsis on the last one.
func ruleFormPlainLinesMax(s string, inner int, color lipgloss.Color, bold bool, maxLines int) []string {
	style := lipgloss.NewStyle().Foreground(color)
	if bold {
		style = style.Bold(true)
	}
	parts := wrapRuleText(s, max(1, inner-2))
	if maxLines > 0 && len(parts) > maxLines {
		parts = parts[:maxLines]
		parts[maxLines-1] = terminal.Truncate(parts[maxLines-1]+terminal.Ellipsis, max(1, inner-2))
	}
	lines := make([]string, len(parts))
	for i, part := range parts {
		lines[i] = "  " + style.Render(part)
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
