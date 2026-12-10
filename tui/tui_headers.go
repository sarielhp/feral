package tui

import (
	"mime"
	"slices"
	"strings"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"
)

// headerLevel is how much of a message's header the message view shows. The
// headers key steps through the levels, and the level stays for the session.
type headerLevel int

const (
	// headersBrief is the default: From, To with addresses, Cc and Bcc by
	// name, Subject, Date and the mailing list when there is one.
	headersBrief headerLevel = iota
	// headersPeople is everyone the message names, each with an address:
	// Sender and Reply-To join From, To, Cc and Bcc.
	headersPeople
	// headersAll is every header, in the order the message has them.
	headersAll
	headerLevelCount
)

func (l headerLevel) String() string {
	switch l {
	case headersPeople:
		return "every address"
	case headersAll:
		return "all headers"
	case headersBrief:
		return "brief"
	default:
		return "brief"
	}
}

// headerRow is one header as the view shows it: a label and a value that is
// one line, however long. A row with no label is text alone.
type headerRow struct {
	label, value string
}

// peopleHeaders are the headers that name people, in the order the people
// level shows them.
var peopleHeaders = []string{"From", "Sender", "Reply-To", "To", "Cc", "Bcc"}

// headerRows are fields as level shows them.
func headerRows(fields []email.HeaderField, level headerLevel) []headerRow {
	dec := new(mime.WordDecoder)
	if level == headersAll {
		rows := make([]headerRow, 0, len(fields))
		for _, f := range fields {
			rows = append(rows, headerRow{f.Name, email.HeaderText(dec, f.Raw)})
		}
		return rows
	}
	var rows []headerRow
	add := func(label, value string) {
		if value = strings.TrimSpace(email.OneLine(value)); value != "" {
			rows = append(rows, headerRow{label, value})
		}
	}
	if level == headersPeople {
		for _, name := range peopleHeaders {
			add(name, everyAddress(dec, firstHeader(fields, name)))
		}
	} else {
		add("From", email.HeaderText(dec, firstHeader(fields, "From")))
		add("To", email.FormatAddressListVerbose(dec, firstHeader(fields, "To")))
		add("Cc", email.FormatAddressListNames(dec, firstHeader(fields, "Cc")))
		add("Bcc", email.FormatAddressListNames(dec, firstHeader(fields, "Bcc")))
	}
	add("Subject", email.HeaderText(dec, firstHeader(fields, "Subject")))
	add("Date", email.HeaderText(dec, firstHeader(fields, "Date")))
	add("List", listHeaderValue(dec, firstHeader(fields, "List-Id")))
	return rows
}

// listHeaderValue is a List-Id header as the brief and every-address levels
// show it: the list's phrase when it has one, then the identifier in angle
// brackets, decoded and stripped of controls like every other header value.
// A value naming no identifier shows nothing -- there is no list to name.
func listHeaderValue(dec *mime.WordDecoder, raw string) string {
	id := email.ParseListID(raw)
	if id == "" {
		return ""
	}
	text := email.HeaderText(dec, raw)
	phrase := text
	if open := strings.Index(text, "<"); open >= 0 {
		phrase = strings.TrimSpace(text[:open])
	}
	if phrase == "" || phrase == id {
		return "<" + id + ">"
	}
	return phrase + " <" + id + ">"
}

// everyAddress is each person raw names, as Name <address>; a header that
// does not parse as addresses is shown as written rather than dropped.
func everyAddress(dec *mime.WordDecoder, raw string) string {
	if list := email.FormatAddressListVerbose(dec, raw); list != "" {
		return list
	}
	return email.HeaderText(dec, raw)
}

// firstHeader is the raw value of the first header called name, or "".
func firstHeader(fields []email.HeaderField, name string) string {
	for _, f := range fields {
		if strings.EqualFold(f.Name, name) {
			return f.Raw
		}
	}
	return ""
}

// wrapHeaderValue is value in pieces of at most room cells, broken after the
// commas between addresses where it can be and anywhere where it must. A
// header the pane cut off used to hide every recipient past its edge.
func wrapHeaderValue(value string, room int) []string {
	return wrapItems(splitAfter(value, ", "), room)
}

// wrapWords is value -- a subject, a date, a place -- in pieces of at most
// room cells, broken between words. Grouped by commas like an address list,
// "Tuesday, Dec 01, 2026 • 15:00" left half a line empty before the year.
func wrapWords(value string, room int) []string {
	return wrapItems(splitAfter(value, " "), room)
}

// wrapItems fills lines of at most room cells with items, starting a new
// line where the next item does not fit and cutting an item wider than room
// at a space if it has one, else at the edge.
func wrapItems(items []string, room int) []string {
	var lines []string
	line := ""
	for _, item := range items {
		if line != "" && runewidth.StringWidth(line+item) > room {
			lines = append(lines, strings.TrimRight(line, " "))
			line = ""
		}
		line += item
		for runewidth.StringWidth(line) > room {
			head := runewidth.Truncate(line, room, "")
			if head == "" {
				break
			}
			// Break between words when the piece has a space: a subject has
			// no commas, and cutting it at the room's edge split words.
			if sp := strings.LastIndexByte(head, ' '); sp > 0 && line[len(head)] != ' ' {
				head = head[:sp+1]
			}
			lines = append(lines, strings.TrimRight(head, " "))
			line = strings.TrimLeft(line[len(head):], " ")
		}
	}
	if line = strings.TrimRight(line, " "); line != "" || len(lines) == 0 {
		lines = append(lines, line)
	}
	return lines
}

// splitAfter is s cut after each sep, the separators kept, so the pieces
// joined are s again.
func splitAfter(s, sep string) []string {
	var parts []string
	for {
		i := strings.Index(s, sep)
		if i < 0 {
			return append(parts, s)
		}
		parts = append(parts, s[:i+len(sep)])
		s = s[i+len(sep):]
	}
}

// wrapsAsAddresses reports whether a header named label holds addresses,
// which break after their commas; any other value breaks between words.
func wrapsAsAddresses(label string) bool {
	return slices.ContainsFunc(peopleHeaders, func(h string) bool { return strings.EqualFold(h, label) })
}

// renderHeaderRows draws rows wrapped to width: each label in the highlight
// colour, each value in the text colour and indented under its first line,
// bidi runs ordered for display.
func (m *tuiModel) renderHeaderRows(b *strings.Builder, rows []headerRow, width int) {
	th := m.theme.Theme()
	for _, row := range rows {
		label := ""
		if row.label != "" {
			label = row.label + ": "
		}
		indent := runewidth.StringWidth(label)
		addresses := wrapsAsAddresses(row.label)
		wrap := wrapWords
		if addresses {
			wrap = wrapHeaderValue
		}
		for i, piece := range wrap(row.value, max(width-indent, 20)) {
			if i == 0 {
				b.WriteString(render.Plain(label).WithFg(render.ColorHighlightFg).Render(th))
			} else {
				b.WriteString(strings.Repeat(" ", indent))
			}
			// An address header is a left-to-right list of entries,
			// each "Name <address>": reorder it in an LTR paragraph
			// so an RTL name's glyphs reverse within themselves and
			// the name stays before its address, as an LTR sender's
			// does. As one RTL paragraph the whole line reversed and
			// the address came first.
			display := email.BidiDisplay(piece)
			if addresses {
				display = email.BidiDisplayIn(piece, email.LeftToRight)
			}
			b.WriteString(render.Plain(display).WithFg(render.ColorFg).Render(th))
			b.WriteString("\n")
		}
	}
}

// detailHeaderRows are the rows the open message shows at the current
// level. A message that could not be read has no fields, only the text
// saying so.
func (m *tuiModel) detailHeaderRows() []headerRow {
	if m.detailFields != nil {
		return headerRows(m.detailFields, m.headerLevel)
	}
	var rows []headerRow
	for _, line := range strings.Split(m.detailH, "\n") {
		label, value, ok := strings.Cut(line, ": ")
		switch {
		case ok && label != "":
			rows = append(rows, headerRow{label, value})
		case line != "":
			rows = append(rows, headerRow{value: line})
		}
	}
	return rows
}

// headerLevelNote is the line above a header block naming the level it
// shows and the key that moves on. It is there at every level, brief
// included: at brief it used to vanish, and the level could not be told
// from the one a press of i had left behind.
func (m *tuiModel) headerLevelNote() string {
	if m.detailFields == nil {
		return ""
	}
	return "Headers: " + m.headerLevel.String() + " (" + m.keyHint(m.screenGroup(), actHeaders) + ")"
}

// cycleHeaders moves the message view to the next header level, wrapping
// back to brief.
func (m *tuiModel) cycleHeaders() (tea.Model, tea.Cmd) {
	m.headerLevel = (m.headerLevel + 1) % headerLevelCount
	m.detailVpDirty = true
	return m, nil
}

// clearDetailHeaders forgets the open message's header.
func (m *tuiModel) clearDetailHeaders() {
	m.detailH = ""
	m.detailFields = nil
}
