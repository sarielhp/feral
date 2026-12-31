package tui

import (
	"fmt"
	"mime"
	"slices"
	"strings"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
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

// The placeholders the message list shows for a message with no sender
// or no subject (the sender column's "(unknown sender)" and "(No
// Subject)"), so a brief or every-address view reads as "missing"
// rather than "hidden": with no From or Subject row at all the two
// cannot be told apart. The all-headers level shows the headers there
// are, placeholders or not, and does not use these.
const (
	missingFromPlaceholder    = "(unknown sender)"
	missingSubjectPlaceholder = "(No Subject)"
)

// orPlaceholder is value, or placeholder when value holds no text to show.
func orPlaceholder(value, placeholder string) string {
	if strings.TrimSpace(email.OneLine(value)) == "" {
		return placeholder
	}
	return value
}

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
			value := everyAddress(dec, firstHeader(fields, name))
			if name == "From" {
				value = orPlaceholder(value, missingFromPlaceholder)
			}
			add(name, value)
		}
	} else {
		add("From", orPlaceholder(email.HeaderText(dec, firstHeader(fields, "From")), missingFromPlaceholder))
		add("To", email.FormatAddressListVerbose(dec, firstHeader(fields, "To")))
		add("Cc", email.FormatAddressListNames(dec, firstHeader(fields, "Cc")))
		add("Bcc", email.FormatAddressListNames(dec, firstHeader(fields, "Bcc")))
	}
	add("Subject", orPlaceholder(email.HeaderText(dec, firstHeader(fields, "Subject")), missingSubjectPlaceholder))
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
		for !fitsCells(line, room) {
			// Measure a bounded window, never the whole rest: the rest
			// measured on every cut made a 160 KB header take seconds on
			// every redraw. A window that fits whole is still a valid
			// piece, so only text of mostly zero-width marks breaks early.
			head := runewidth.Truncate(terminal.ClusterPrefix(line, room*terminal.MaxCellBytes), room, "")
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
// fitsCells reports whether s is at most room cells, measuring it only when
// it is short enough in bytes that it might be.
func fitsCells(s string, room int) bool {
	return len(s) <= room*terminal.MaxCellBytes && runewidth.StringWidth(s) <= room
}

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

// headerLinePlan is one header row as it will be drawn: its label with the
// colon, the pieces its value wraps to (one piece for a collapsed brief
// recipient), and the width in cells of its first line as drawn, label and
// value together. The level note and the attachment badge are both placed
// from these widths before anything is written, so neither displaces the
// other by arriving first.
type headerLinePlan struct {
	name       string
	label      string
	indent     int
	pieces     []string
	addresses  bool
	firstWidth int
}

// planHeaderRows is rows wrapped to width. A collapsed brief recipient is
// its one computed line; every other row wraps between words, or after the
// commas between addresses for a header that names people.
func (m *tuiModel) planHeaderRows(rows []headerRow, width int) []headerLinePlan {
	plans := make([]headerLinePlan, 0, len(rows))
	for _, row := range rows {
		label := ""
		if row.label != "" {
			label = row.label + ": "
		}
		indent := terminal.Cells(label)
		addresses := wrapsAsAddresses(row.label)
		wrap := wrapWords
		if addresses {
			wrap = wrapHeaderValue
		}
		var pieces []string
		if value, ok := m.briefCollapsed(row, label, width); ok {
			pieces = []string{value}
		} else {
			pieces = wrap(row.value, max(width-indent, 20))
		}
		first := ""
		if len(pieces) > 0 {
			first = headerPieceDisplay(pieces[0], addresses)
		}
		plans = append(plans, headerLinePlan{
			name: row.label, label: label, indent: indent,
			pieces: pieces, addresses: addresses,
			firstWidth: indent + terminal.Cells(first),
		})
	}
	return plans
}

// headerPieceDisplay is piece ordered for display. An address header is a
// left-to-right list of entries, each "Name <address>": reorder it in an
// LTR paragraph so an RTL name's glyphs reverse within themselves and the
// name stays before its address, as an LTR sender's does. As one RTL
// paragraph the whole line reversed and the address came first.
func headerPieceDisplay(piece string, addresses bool) string {
	if addresses {
		return email.BidiDisplayIn(piece, email.LeftToRight)
	}
	return email.BidiDisplay(piece)
}

// headerNoteRow is the index of the first row whose first line has room for
// note beside two spaces, or -1 when none does. A collapsed recipient row
// is planned like any other: it takes the note when it is the first row
// with that room.
func headerNoteRow(plans []headerLinePlan, note string, width int) int {
	if note == "" {
		return -1
	}
	for i, plan := range plans {
		if width-plan.firstWidth-terminal.Cells(note) >= 2 {
			return i
		}
	}
	return -1
}

// renderHeaderRows draws rows wrapped to width: each label in the highlight
// colour, each value in the text colour and indented under its first line,
// bidi runs ordered for display. The header-level note rides right-aligned
// at the end of the first header row's first line that has room for it; a
// block with no such line writes it as its own line first, as it was drawn
// before it shared a line. The attachment badge rides right-aligned at the
// end of the Date row when that row has room for it, else of the first
// other row with room; when no row has room it keeps its own line above
// the headers, as it was drawn before it shared one.
func (m *tuiModel) renderHeaderRows(b *strings.Builder, rows []headerRow, width int) {
	th := m.theme.Theme()
	note := m.headerLevelNote()
	plans := m.planHeaderRows(rows, width)
	noteRow := headerNoteRow(plans, note, width)
	badge, hasBadge := m.currentAttachmentBadge()
	badgeRow := -1
	var placed placedAttachmentBadge
	if hasBadge {
		var ok bool
		badgeRow, placed, ok = badge.place(plans, noteRow, width)
		if !ok {
			b.WriteString(render.Plain(badge.fallback(width)).WithFg(render.ColorDate).Render(th) + "\n")
		}
	}
	if note != "" && noteRow < 0 {
		b.WriteString(render.Plain(note).WithFg(render.ColorDate).Render(th) + "\n")
	}
	var out strings.Builder
	for i, plan := range plans {
		for j, piece := range plan.pieces {
			if j == 0 {
				out.WriteString(render.Plain(plan.label).WithFg(render.ColorHighlightFg).Render(th))
			} else {
				out.WriteString(strings.Repeat(" ", plan.indent))
			}
			out.WriteString(render.Plain(headerPieceDisplay(piece, plan.addresses)).WithFg(render.ColorFg).Render(th))
			if j == 0 && i == noteRow {
				m.appendHeaderNote(&out, note, plan.firstWidth, width)
			}
			if j == 0 && i == badgeRow {
				placed.appendTo(&out, plan.firstWidth, width, th)
			}
			out.WriteString("\n")
		}
	}
	b.WriteString(out.String())
}

// appendHeaderNote writes note right-aligned after a header row's first
// line when at least two spaces fit between the line and the note, and
// reports whether it did. drawn is that line's width in cells, before any
// note.
func (m *tuiModel) appendHeaderNote(out *strings.Builder, note string, drawn, width int) bool {
	if note == "" {
		return false
	}
	pad := width - drawn - terminal.Cells(note)
	if pad < 2 {
		return false
	}
	out.WriteString(strings.Repeat(" ", pad))
	out.WriteString(render.Plain(note).WithFg(render.ColorDate).Render(m.theme.Theme()))
	return true
}

// attachmentBadge is what the open message's attachments say in a header
// row: the icons, the count, the names and the attachments action's key.
// The clock joins the paperclip when the message carries an invitation,
// whether an attachment is one or the message is marked as carrying one.
type attachmentBadge struct {
	prefix string
	names  string
	count  int
	key    string
}

// placedAttachmentBadge is an attachmentBadge cut to one row: main in the
// badge colour, hint -- the key in angle brackets -- in the hint colour.
type placedAttachmentBadge struct {
	main string
	hint string
}

// currentAttachmentBadge is the open message's badge, or false when it has
// no attachments to name.
func (m *tuiModel) currentAttachmentBadge() (attachmentBadge, bool) {
	if len(m.attachments) == 0 {
		return attachmentBadge{}, false
	}
	var names []string
	hasICS := false
	for _, a := range m.attachments {
		names = append(names, a.Filename)
		if email.IsICSAttachment(a) {
			hasICS = true
		}
	}
	if !hasICS && m.eIdx >= 0 && m.eIdx < len(m.emails) && m.emails[m.eIdx].HasICS {
		hasICS = true
	}
	prefix := "📎"
	if hasICS {
		prefix = "⏰ 📎"
	}
	return attachmentBadge{
		prefix: prefix,
		names:  strings.Join(names, ", "),
		count:  len(m.attachments),
		key:    m.keyHint(m.screenGroup(), actAttachments),
	}, true
}

// hint is the key part as the row shows it, or "" when the attachments
// action has no key bound.
func (b attachmentBadge) hint() string {
	if b.key == "" {
		return ""
	}
	return "<" + b.key + ">"
}

// countText is the badge with no names: the icons and the count.
func (b attachmentBadge) countText() string {
	return fmt.Sprintf("%s %d", b.prefix, b.count)
}

// minimalWidth is countText with the hint beside it, in cells: the least
// room a row needs, beside two spaces, to carry the badge at all.
func (b attachmentBadge) minimalWidth() int {
	width := terminal.Cells(b.countText())
	if hint := b.hint(); hint != "" {
		width += 1 + terminal.Cells(hint)
	}
	return width
}

// forBudget is the badge cut to budget cells: the names after the count,
// cut with fitMiddle to what the budget leaves them, or the count alone
// when no name fits that cut.
func (b attachmentBadge) forBudget(budget int) placedAttachmentBadge {
	hint := b.hint()
	head := fmt.Sprintf("%s %d: ", b.prefix, b.count)
	room := budget - terminal.Cells(head)
	if hint != "" {
		room -= 1 + terminal.Cells(hint)
	}
	if names := attachmentBadgeNames(b.names, room); names != "" {
		return placedAttachmentBadge{main: head + names, hint: hint}
	}
	return placedAttachmentBadge{main: b.countText(), hint: hint}
}

// attachmentBadgeNames is joined cut to room cells for a badge, or "" when
// no name fits that cut. A cut that keeps the extension -- fitMiddle's, as
// the attachment list cuts -- shows a name; one too small to keep any of
// the name and its extension ("Qu…" of a long ".pdf" name) shows none, and
// the badge falls back to the count alone.
func attachmentBadgeNames(joined string, room int) string {
	if room < 1 || joined == "" {
		return ""
	}
	if terminal.Cells(joined) <= room {
		return joined
	}
	cut := fitMiddle(joined, room)
	ext := fileExtension(joined)
	if ext != "" && !strings.HasSuffix(cut, ext) {
		return ""
	}
	// A stub such as "Quar….pdf" or "i….ics" names nothing; below
	// minNameStem cells of the name the count alone says more.
	stem := strings.ReplaceAll(strings.TrimSuffix(cut, ext), terminal.Ellipsis, "")
	if terminal.Cells(stem) < minNameStem {
		return ""
	}
	return cut
}

// minNameStem is the fewest cells of a cut attachment name, its extension
// and the ellipsis aside, worth showing on a header line.
const minNameStem = 8

// place is the row the badge rides and the badge cut to that row's room:
// the Date row when its first line has room for the count alone beside two
// spaces, else the first other row with that room. The row holding the
// level note never carries it, and no continuation line does -- plans hold
// first lines only. ok is false when no row has the room.
func (b attachmentBadge) place(plans []headerLinePlan, noteRow, width int) (int, placedAttachmentBadge, bool) {
	dateRow := -1
	for i, plan := range plans {
		if strings.EqualFold(plan.name, "Date") {
			dateRow = i
			break
		}
	}
	order := make([]int, 0, len(plans))
	if dateRow >= 0 {
		order = append(order, dateRow)
	}
	for i := range plans {
		if i != dateRow {
			order = append(order, i)
		}
	}
	for _, idx := range order {
		if idx == noteRow {
			continue
		}
		if width-plans[idx].firstWidth-b.minimalWidth() < 2 {
			continue
		}
		return idx, b.forBudget(width - plans[idx].firstWidth - 2), true
	}
	return -1, placedAttachmentBadge{}, false
}

// fallback is the badge as its own line above the headers, as it was drawn
// before it shared a header row: the names cut with fitMiddle so the hint
// stands, the whole cut to width.
func (b attachmentBadge) fallback(width int) string {
	head := fmt.Sprintf("%s Attachments (%d): ", b.prefix, b.count)
	hint := fmt.Sprintf(" (Press '%s' to manage)", b.key)
	room := width - terminal.Cells(head) - terminal.Cells(hint)
	return fitCells(head+fitMiddle(b.names, room)+hint, width)
}

// appendTo writes the badge right-aligned after a header row's first line
// when at least two spaces fit between the line and the badge, and reports
// whether it did. drawn is that line's width in cells, before any badge.
// The badge proper is in the badge colour; the key part alone is in the
// hint colour.
func (p placedAttachmentBadge) appendTo(out *strings.Builder, drawn, width int, th *render.Theme) bool {
	total := terminal.Cells(p.main)
	if p.hint != "" {
		total += 1 + terminal.Cells(p.hint)
	}
	pad := width - drawn - total
	if pad < 2 {
		return false
	}
	out.WriteString(strings.Repeat(" ", pad))
	out.WriteString(render.Plain(p.main).WithFg(render.ColorDate).Render(th))
	if p.hint != "" {
		out.WriteString(" ")
		out.WriteString(render.Plain(p.hint).WithFg(render.ColorHint).Render(th))
	}
	return true
}

// isBriefRecipient reports whether label is a header the brief level
// collapses to one line when it does not fit: To, Cc or Bcc.
func isBriefRecipient(label string) bool {
	return strings.EqualFold(label, "To") || strings.EqualFold(label, "Cc") || strings.EqualFold(label, "Bcc")
}

// briefCollapsed is row's value on one line at the brief level when the
// value as drawn today does not fit the pane with its label. ok is false
// when the row is drawn as today: another level, a header brief never
// collapses, or a value that already fits on one line. A single recipient
// is never collapsed: its one line is today's text cut with an ellipsis.
func (m *tuiModel) briefCollapsed(row headerRow, label string, width int) (string, bool) {
	if m.headerLevel != headersBrief || !isBriefRecipient(row.label) {
		return "", false
	}
	if terminal.Cells(label)+terminal.Cells(row.value) <= width {
		return "", false
	}
	room := width - terminal.Cells(label)
	if room < 1 {
		return terminal.Truncate(row.value, room), true
	}
	items := m.briefRecipientItems(row)
	if len(items) <= 1 {
		return terminal.Truncate(row.value, room), true
	}
	return m.collapseBriefItems(items, room)
}

// collapseBriefItems is items on one line of room cells: as many whole
// items as fit, then the count of those left out. A pane too narrow for
// one whole item drops the count before any item is cut.
func (m *tuiModel) collapseBriefItems(items []string, room int) (string, bool) {
	if text, ok := fitBriefItems(items, room, true); ok {
		return text, true
	}
	if text, ok := fitBriefItems(items, room, false); ok {
		return text, true
	}
	return truncatedBriefItems(items, room)
}

// fitBriefItems is as many whole items as fit budget cells, joined as a
// list, with the count of those left out when withCount holds. ok is
// false when not even the first item fits whole.
func fitBriefItems(items []string, budget int, withCount bool) (string, bool) {
	shown, used := 0, 0
	for shown < len(items) {
		next := used + terminal.Cells(items[shown])
		if shown > 0 {
			next += 2
		}
		suffix := ""
		if withCount {
			suffix = briefCountSuffix(shown+1, len(items))
		}
		if next+terminal.Cells(suffix) > budget {
			break
		}
		used = next
		shown++
	}
	if shown == 0 {
		return "", false
	}
	text := strings.Join(items[:shown], ", ")
	if withCount {
		text += briefCountSuffix(shown, len(items))
	}
	return text, true
}

// briefCountSuffix is the "+N more" for the items past shown, or "" when
// shown already covers every item.
func briefCountSuffix(shown, total int) string {
	if shown >= total {
		return ""
	}
	return fmt.Sprintf(" +%d more", total-shown)
}

// truncatedBriefItems is the first item cut to one line when no whole
// item fits the room: cut with an ellipsis and the count of the rest.
func truncatedBriefItems(items []string, room int) (string, bool) {
	suffix := briefCountSuffix(1, len(items))
	if budget := room - terminal.Cells(suffix); budget >= 2 {
		return terminal.Truncate(items[0], budget) + suffix, true
	}
	return terminal.Truncate(items[0], room), true
}

// briefRecipientItems are row's recipients as names, the name else the
// address, in header order -- except the user's own addresses, shown
// once as "you" at the front. The you rule belongs to the collapsed form
// only; a line that fits is drawn as today, own addresses and all.
func (m *tuiModel) briefRecipientItems(row headerRow) []string {
	own := m.ownAddresses()
	var rest []string
	you := false
	for _, r := range m.briefRecipients(row) {
		if isOwnAddress(r.Address, own) {
			you = true
			continue
		}
		name := r.Name
		if name == "" {
			name = r.Address
		}
		if name != "" {
			rest = append(rest, name)
		}
	}
	if !you {
		return rest
	}
	return append([]string{"you"}, rest...)
}

// isOwnAddress reports whether addr is one of the user's own addresses.
// OwnAddresses lower-cases its keys, so the bare address is lowered to
// meet them; the comparison is case-insensitive either way it is written.
func isOwnAddress(addr string, own map[string]bool) bool {
	if addr == "" || own == nil {
		return false
	}
	return own[strings.ToLower(strings.TrimSpace(addr))]
}

// briefRecipients are row's recipients parsed from the open message's
// header as it arrived, so an own address keeps its address for the you
// rule and a name holding a comma stays one recipient. A row built from
// text alone (no fields) parses its displayed value instead.
func (m *tuiModel) briefRecipients(row headerRow) []email.ParsedRecipient {
	dec := new(mime.WordDecoder)
	source := row.value
	if m.detailFields != nil {
		if raw := firstHeader(m.detailFields, row.label); raw != "" {
			source = raw
		}
	}
	recipients := email.ParseRecipientList(dec, source)
	if len(recipients) > 0 {
		return recipients
	}
	return email.ParseRecipientList(dec, row.value)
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

// headerLevelNote names the level a header block shows and the key that
// moves on from it. It is there at every level, brief included: at brief
// it used to vanish, and the level could not be told from the one a press
// of i had left behind. The block draws it at the right end of its first
// roomy header line, or as a line of its own when no header line has room.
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
