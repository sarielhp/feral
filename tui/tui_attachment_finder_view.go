package tui

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
)

// attFinderRow is one entry fitted to the columns and styled.
func attFinderRow(e attFinderEntry, selected bool, nameW, typeW, sizeW, senderW, dateW int, t *render.Theme) string {
	text := terminal.Fit(email.SanitizeLine(e.name), nameW) + " " +
		terminal.Fit(email.SanitizeLine(e.typ), typeW) + " " +
		terminal.Fit(formatFileSize(e.size), sizeW) + " " +
		terminal.Fit(email.SanitizeLine(e.sender), senderW) + " " +
		terminal.Fit(email.SanitizeLine(e.fileDate), dateW)
	text = strings.TrimRight(text, " ")
	if selected {
		return lipgloss.NewStyle().Background(lipgloss.Color(t.Get(render.ColorHighlightBg))).
			Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg))).Bold(true).Render(text)
	}
	return lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorFg))).Render(text)
}

// attFinderCols is the column layout at width: name, type, size, sender,
// date. Columns and their four single-space separators plus the two-space
// row prefix never exceed the width.
func attFinderCols(width int) (nameW, typeW, sizeW, senderW, dateW int) {
	sizeW, dateW = 9, 12
	switch {
	case width >= 100:
		return 27, 22, sizeW, 24, dateW
	case width >= 80:
		// 24+18+9+16+12 + 4 separators + 2 prefix = 85 > 80, so the name,
		// type and sender give up their cells here.
		return 20, 14, sizeW, 13, dateW
	default:
		// 60 columns: name 14, type 10, sender 7 sums to 58 with the
		// prefix and separators within the width.
		return 14, 10, sizeW, 7, dateW
	}
}

// renderAttFinder draws the finder: header (scope, counts, uncached),
// column header with the sort marked, rows, and the key hints.
func (m *tuiModel) renderAttFinder() string {
	f := m.attFinder
	if f == nil {
		return ""
	}
	t := m.theme.Theme()
	bg := lipgloss.Color("#1a1a35")
	width := m.width
	if width < 1 {
		width = 80
	}
	headerStyle := lipgloss.NewStyle().Background(lipgloss.Color("#2a2a55")).
		Foreground(lipgloss.Color("#ffd700")).Bold(true).Padding(0, 1)
	divStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorBorder)))
	dimStyle := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color(t.Get(render.ColorDate)))
	keyStyle := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("#ffd700")).Bold(true)

	vis := f.visible()
	// The header style pads one cell each side, so its text gets width-2.
	header := headerStyle.Render(attFinderTitleLine(f, len(vis), width))
	div := divStyle.Render(strings.Repeat("─", width))
	nameW, typeW, sizeW, senderW, dateW := attFinderCols(width)
	colHead := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color(t.Get(render.ColorDate))).Bold(true).
		Render(attFinderHeaderLine(f, nameW, typeW, sizeW, senderW, dateW, width))

	footerParts := []string{
		keyStyle.Render("[Enter] Open"),
		keyStyle.Render("[s] Save"),
		keyStyle.Render("[f] Fetch missing"),
		keyStyle.Render("[/] Filter"),
		keyStyle.Render("[o] Sort"),
		keyStyle.Render("[r] Reverse"),
		keyStyle.Render("[a] Whole account"),
		keyStyle.Render("[j/k] Move"),
		dimStyle.Render("[Esc] Close"),
	}
	hints := attFinderHints
	if f.typing {
		// While the filter is being typed Esc clears it (Enter commits it);
		// "[Esc] Close" named a key that only ended the typing.
		footerParts = []string{
			keyStyle.Render("Enter: done") + dimStyle.Render(" · ") + keyStyle.Render("Esc: clear"),
		}
		hints = attFinderTypingHints
	}
	footer := markHints(fitHints(width-1, "  ", footerParts), hints...)

	avail := attFinderAvail(m, footer)
	lines := []string{header, div, colHead}
	if len(vis) == 0 {
		if len(f.entries) == 0 && !f.scanNeeded {
			lines = append(lines, dimStyle.Render("  No attachments in cached messages of this scope."))
		} else {
			lines = append(lines, dimStyle.Render("  No attachments match the filter."))
		}
	} else {
		start := attFinderStart(f.cursor, avail)
		end := min(len(vis), start+avail)
		for i := start; i < end; i++ {
			e := vis[i]
			row := attFinderRow(e, i == f.cursor, nameW, typeW, sizeW, senderW, dateW, t)
			lines = append(lines, rowZone(frameAttFinder, i, 0, "  "+row))
		}
		if end < len(vis) {
			lines = append(lines, dimStyle.Render(fmt.Sprintf("  … %d more", len(vis)-end)))
		}
	}
	// Pad to the body the height budgets: header, divider and column head
	// (3) plus avail rows, so the status line lands just above the footer.
	for len(lines) < avail+3 {
		lines = append(lines, "")
	}
	switch {
	case f.typing:
		lines = append(lines, keyStyle.Render(terminal.Truncate("  /"+email.SanitizeLine(f.filter)+"█", width)))
	case m.saveStatusFresh():
		lines = append(lines, lipgloss.NewStyle().Foreground(lipgloss.Color("#88c0d0")).Bold(true).
			Render(terminal.Truncate("  "+email.SanitizeLine(m.saveStatus), width)))
	default:
		lines = append(lines, "")
	}
	lines = append(lines, div, footer)
	content := strings.Join(lines, "\n")
	return lipgloss.NewStyle().Background(bg).Width(width).Height(max(1, m.height-m.errorBannerRows())).Render(content)
}

// attFinderTitleLine is the finder's header text, fitted to the width the
// header style leaves (it pads one cell each side). With a filter the count
// is the visible rows of the whole scan ("0 of 1"), never the scan's total
// alone. A scope too long for the width is cut with an ellipsis ahead of
// the counts and the filter, which stay whole; "all cached" gives up its
// cells before either, since it says only that nothing is missing.
func attFinderTitleLine(f *attFinderState, visCount, width int) string {
	avail := max(1, width-2)
	count := fmt.Sprintf("%d found", len(f.entries))
	if f.filter != "" {
		count = fmt.Sprintf("%d of %d", visCount, len(f.entries))
	}
	suffixParts := []string{count}
	switch {
	case f.uncached > 0:
		suffixParts = append(suffixParts, fmt.Sprintf("%d messages not cached yet — f fetches them", f.uncached))
	case f.scanNeeded:
		suffixParts = append(suffixParts, "scanning…")
	default:
		suffixParts = append(suffixParts, "all cached")
	}
	if f.truncated {
		suffixParts = append(suffixParts, attFinderNote())
	}
	if f.filter != "" {
		suffixParts = append(suffixParts, "filter: "+email.SanitizeLine(f.filter))
	}
	return fitAttFinderTitle(f, suffixParts, avail)
}

// fitAttFinderTitle fits "Attachments — <scope>" and its suffix parts to
// avail cells. Parts give up their cells before the count and the filter:
// first "all cached" (it says only that nothing is missing), then the long
// uncached sentence shortened, then that status dropped altogether -- the
// footer's Fetch hint still names it. Only then is the scope cut, with an
// ellipsis, ahead of what remains.
func fitAttFinderTitle(f *attFinderState, parts []string, avail int) string {
	const sep = "  ·  "
	const prefix = "Attachments — "
	title := prefix + f.scopeName()
	join := func(ps []string) string { return strings.Join(append([]string{title}, ps...), sep) }
	if full := join(parts); terminal.Cells(full) <= avail {
		return full
	}
	parts = dropAttFinderPart(parts, "all cached")
	if full := join(parts); terminal.Cells(full) <= avail {
		return full
	}
	if f.uncached > 0 {
		long := fmt.Sprintf("%d messages not cached yet — f fetches them", f.uncached)
		short := fmt.Sprintf("%d not cached", f.uncached)
		parts = replaceAttFinderPart(parts, long, short)
		if full := join(parts); terminal.Cells(full) <= avail {
			return full
		}
	}
	if cut, ok := truncatedScopeTitle(f, prefix, sep, parts, avail); ok {
		return cut
	}
	status := attFinderStatusPart(f)
	parts = dropAttFinderPart(parts, status)
	if full := join(parts); terminal.Cells(full) <= avail {
		return full
	}
	if cut, ok := truncatedScopeTitle(f, prefix, sep, parts, avail); ok {
		return cut
	}
	return terminal.Truncate(join(parts), avail)
}

// attFinderStatusPart is the header's cache-status part, long or short.
func attFinderStatusPart(f *attFinderState) string {
	switch {
	case f.uncached > 0:
		return fmt.Sprintf("%d not cached", f.uncached)
	case f.scanNeeded:
		return "scanning…"
	default:
		return "all cached"
	}
}

// truncatedScopeTitle cuts the scope to what the parts leave, when at
// least four cells remain for it: a scope of one cell says nothing.
func truncatedScopeTitle(f *attFinderState, prefix, sep string, parts []string, avail int) (string, bool) {
	suffix := strings.Join(parts, sep)
	room := avail - terminal.Cells(prefix) - terminal.Cells(sep) - terminal.Cells(suffix)
	if room < 4 {
		return "", false
	}
	return prefix + terminal.Truncate(f.scopeName(), room) + sep + suffix, true
}

// dropAttFinderPart is parts without part.
func dropAttFinderPart(parts []string, part string) []string {
	out := parts[:0]
	for _, p := range parts {
		if p != part {
			out = append(out, p)
		}
	}
	return out
}

// replaceAttFinderPart is parts with old exchanged for replacement.
func replaceAttFinderPart(parts []string, old, replacement string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = p
		if p == old {
			out[i] = replacement
		}
	}
	return out
}

// scopeName is the header's scope: the folder, or the whole account.
func (f *attFinderState) scopeName() string {
	if f.unified {
		return "All Inboxes"
	}
	if f.whole {
		if f.account != "" {
			return "whole account " + email.SanitizeLine(f.account)
		}
		return "whole account"
	}
	if f.folder != "" {
		return email.SanitizeLine(folderDisplayName(f.folder))
	}
	return email.SanitizeLine(folderDisplayName(f.name))
}

// attFinderAvail is the rows the finder gets: the height less the header,
// column header, status line, divider and footer rows it draws. The error
// banner (withErrorBanner in the layer) takes one more when it is up.
func attFinderAvail(m *tuiModel, footer string) int {
	lines := 3 // header, divider, column header
	lines++    // the status or filter line
	lines++    // the footer divider
	footerLines := 1
	if footer != "" {
		footerLines = strings.Count(footer, "\n") + 1
	}
	lines += footerLines
	if m.showError {
		lines++
	}
	avail := m.height - lines
	if avail < 1 {
		avail = 1
	}
	// When the entries overflow, renderAttFinder adds a "… N more" line
	// on top of the rows: reserve its row so the title is not cropped.
	if m.attFinder != nil && len(m.attFinder.visible()) > avail && avail > 1 {
		avail--
	}
	return avail
}

// attFinderStart is the first row of the window of avail rows on cursor.
func attFinderStart(cursor, avail int) int {
	if avail < 1 {
		avail = 1
	}
	start := cursor - avail + 1
	if start < 0 {
		start = 0
	}
	return start
}

// attFinderHeaderLine is the column header, the sort column marked.
func attFinderHeaderLine(f *attFinderState, nameW, typeW, sizeW, senderW, dateW, width int) string {
	mark := func(key attSortKey, label string) string {
		if f.sort == key {
			if f.desc {
				return label + " v"
			}
			return label + " ^"
		}
		return label
	}
	line := "  " + terminal.Fit(mark(attSortName, "Name"), nameW) + " " +
		terminal.Fit(mark(attSortType, "Type"), typeW) + " " +
		terminal.Fit(mark(attSortSize, "Size"), sizeW) + " " +
		terminal.Fit(mark(attSortSender, "Sender"), senderW) + " " +
		terminal.Fit(mark(attSortDate, "Date"), dateW)
	return terminal.Truncate(line, width)
}
