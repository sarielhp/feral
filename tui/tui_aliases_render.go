package tui

import (
	"fmt"
	"strings"

	"github.com/mattn/go-runewidth"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
)

// renderAliasBrowser is the overlay: a stage-dependent dialog, drawn the way
// the contacts picker is drawn — centred, filling the terminal.
func renderAliasBrowser(m *tuiModel) string {
	t := m.theme.Theme()
	b := m.aliasView
	dialogWidth := min(100, max(20, m.width-4))
	if m.width > 0 && dialogWidth > m.width {
		dialogWidth = m.width
	}
	inner := max(10, dialogWidth-4)
	head := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg)))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorDate)))
	fg := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorFg)))

	lines := renderAliasStage(m, *b, head, fg, dim, inner)
	if b.status != "" {
		lines = append(lines, "", head.Render(truncateTo("  "+b.status, inner)))
	}
	hints := fitHints(inner, "   ", aliasHints(*b))
	lines = append(lines, "", dim.Render(markHints(hints,
		hint{"Enter", "enter"}, hint{"Esc", "esc"})))

	dialog := lipgloss.NewStyle().
		Width(dialogWidth).
		BorderStyle(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(t.Get(render.ColorBorder))).
		Padding(1, 2).
		Render(strings.Join(lines, "\n"))
	return lipgloss.NewStyle().Width(m.width).Height(max(10, m.height-m.errorBannerRows())).
		Align(lipgloss.Center, lipgloss.Center).Render(dialog)
}

// renderAliasStage is each stage's header, search or prompt and rows.
func renderAliasStage(m *tuiModel, b aliasBrowser, head, fg, dim lipgloss.Style, inner int) []string {
	switch {
	case b.nickStage:
		return renderAliasNickStage(b, head, fg, dim, inner)
	case b.detail != nil:
		return renderAliasDetail(b, head, fg, dim, inner)
	case b.adding:
		lines := []string{
			head.Render("ALIASES  ▸  pick an address"),
			"",
			fmt.Sprintf("Search: %s▏    %s", b.addQuery, dim.Render(fmt.Sprintf("%d candidates", len(b.addResults)))),
			"",
		}
		if len(b.addResults) == 0 {
			return append(lines, dim.Render("  No address matches. Keep typing, or Esc to go back."))
		}
		return append(lines, aliasRows(frameAliases, aliasCandidateRow, b.addResults, b.addCursor, m.aliasBrowserRows(), inner, head, fg, dim)...)
	default:
		lines := []string{
			head.Render("ALIASES"),
			"",
			fmt.Sprintf("Search: %s▏    %s", b.query, dim.Render(fmt.Sprintf("%d contacts", len(b.results)))),
			"",
		}
		if len(b.results) == 0 {
			return append(lines, dim.Render("  No matching entries. Ctrl+n adds an alias."))
		}
		return append(lines, aliasRows(frameAliases, aliasListRow, b.results, b.cursor, m.aliasBrowserRows(), inner, head, fg, dim)...)
	}
}

// renderAliasDetail is the open entry's window: what the contact is, then
// the actions on the person.
func renderAliasDetail(b aliasBrowser, head, fg, dim lipgloss.Style, inner int) []string {
	c := *b.detail
	name := c.Name
	if name == "" {
		name = c.PrimaryEmail()
	}
	field := func(label, value string) string {
		return "  " + dim.Render(fitTo(label, 10)) + " " + fg.Render(truncateTo(value, inner-13))
	}
	lines := []string{
		head.Render("ALIASES  ▸  entry"),
		"",
		field("Name:", name),
	}
	if c.IsGroup() {
		lines = append(lines, field("Members:", strings.Join(c.Emails, ", ")))
	} else {
		lines = append(lines, field("Address:", c.PrimaryEmail()))
		if rest := otherEmails(c); len(rest) > 0 {
			lines = append(lines, field("Emails:", strings.Join(rest, ", ")))
		}
	}
	if aliases := c.AllAliases(); len(aliases) > 0 {
		lines = append(lines, field("Aliases:", strings.Join(aliases, ", ")))
	}
	if c.Source != "" {
		lines = append(lines, field("Source:", c.Source))
	}
	if c.Notes != "" {
		lines = append(lines, field("Notes:", c.Notes))
	}

	lines = append(lines, "",
		fmt.Sprintf("  %s   write to %s", head.Render("c"), truncateTo(name, 40)))
	if !c.IsGroup() && c.PrimaryEmail() != "" {
		lines = append(lines, fmt.Sprintf("  %s   the latest %d emails from %s",
			head.Render("l"), aliasLastEmailsLimit, truncateTo(c.PrimaryEmail(), 40)))
	}
	if c.PrimaryEmail() != "" {
		verb := "add an alias and name"
		switch {
		case c.IsGroup() && c.DisplayAlias() != "":
			verb = "edit alias and name " + truncateTo(c.DisplayAlias(), 30)
		case len(c.Aliases) > 0:
			verb = "edit alias and name " + truncateTo(c.Aliases[0], 30)
		}
		lines = append(lines, fmt.Sprintf("  %s   %s", head.Render("e"), verb))
	}
	lines = append(lines, fmt.Sprintf("  %s  back to the list", head.Render("Enter")))
	return lines
}

// otherEmails is a contact's addresses besides its primary one.
func otherEmails(c contacts.Contact) []string {
	var rest []string
	for _, e := range c.Emails {
		if e != c.PrimaryEmail() {
			rest = append(rest, e)
		}
	}
	return rest
}

// aliasTargetLine is a contact as the naming stage shows it.
func aliasTargetLine(c contacts.Contact) string {
	name := c.Name
	if name == "" {
		name = c.PrimaryEmail()
	}
	return truncateTo(fmt.Sprintf("%s  <%s>", name, c.PrimaryEmail()), 90)
}

// aliasHints are the stage's navigation hints, each a whole hint part that
// the footer lays out over as many rows as it needs.
func aliasHints(b aliasBrowser) []string {
	switch {
	case b.nickStage:
		return aliasNickHints(b)
	case b.detail != nil:
		if b.detail.PrimaryEmail() == "" {
			return []string{"c: write to them", "Enter: back", "Esc: back"}
		}
		if b.detail.IsGroup() {
			return []string{"c: write", "e: alias and name", "Enter: back", "Esc: back"}
		}
		return []string{"c: write", "l: latest mail", "e: alias and name", "Enter: back"}
	case b.adding:
		return []string{"type: search", "↑/↓: move", "Enter: choose", "Esc: back"}
	default:
		if b.fromPicker {
			return []string{"type: search", "↑/↓: move", "Enter: add", "Ctrl+E: edit alias and name", "Ctrl+n: new alias", "Esc: back"}
		}
		return []string{"type: search", "↑/↓: move", "Ctrl+E: edit alias and name", "Ctrl+n: new alias", "Esc: close"}
	}
}

// aliasWindow holds what a visible window of alias rows needs, folded once so
// the list and candidate rows share it.
type aliasWindow struct {
	rows, inner   int
	cursor        int
	head, fg, dim lipgloss.Style
}

// aliasRows renders the visible window of a list-stage table, whatever its
// row format: browsing, or the new-alias candidates.
func aliasRows[C any](kind string, row func(C, lipgloss.Style) string, items []C, cursor, rows, inner int, head, fg, dim lipgloss.Style) []string {
	w := aliasWindow{rows: rows, inner: inner - 2, cursor: cursor, head: head, fg: fg, dim: dim}
	start := 0
	if w.cursor >= w.rows {
		start = w.cursor - w.rows + 1
	}
	end := min(len(items), start+w.rows)
	var out []string
	for i := start; i < end; i++ {
		line := truncateTo(row(items[i], fg), w.inner)
		if i == w.cursor {
			out = append(out, rowZone(kind, i, 0, w.head.Render("> "+line)))
			continue
		}
		out = append(out, rowZone(kind, i, 0, w.fg.Render("  "+line)))
	}
	if len(items) > w.rows {
		out = append(out, w.dim.Render(fmt.Sprintf("  %d-%d of %d", start+1, end, len(items))))
	}
	return out
}

// aliasListRow is one contact of the browsing list: its alias, name, address,
// and where it came from.
func aliasListRow(c contacts.Contact, _ lipgloss.Style) string {
	alias := c.DisplayAlias()
	if alias == "" {
		alias = "—"
	}
	name := c.Name
	if name == "" {
		name = "—"
	}
	// Columns by display width, not bytes, so a Hebrew or CJK name does not
	// push the address column out of line.
	return fitTo(alias, 12) + " " + fitTo(name, 22) + " " + fitTo(c.PrimaryEmail(), 28) + " " + c.Source
}

// aliasCandidateRow is one address the new-alias flow offers, with how often
// it was seen: the picker's line, plus the message sender's origin tag.
func aliasCandidateRow(sc contacts.ScoredContact, _ lipgloss.Style) string {
	line := contactLine(sc)
	if sc.Source == "this message" {
		line += "   ← this message's sender"
	}
	return line
}

// fitTo is s cut and padded to exactly width display columns.
func fitTo(s string, width int) string {
	return padTo(runewidth.Truncate(s, width, "…"), width)
}
