package tui

import (
	"fmt"
	"strings"

	"github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"
)

func (m *tuiModel) buildDetailHeaders(vw int) string {
	var hdrs strings.Builder
	if m.eIdx >= 0 && m.eIdx < len(m.emails) {
		em := m.emails[m.eIdx]
		if em.IsSpam || em.IsPolitical || em.IsBlacklisted {
			badge := "[SPAM]"
			if em.IsPolitical {
				badge = "[POLI]"
			}
			if em.IsBlacklisted {
				badge = "[BLACKLIST]"
			}
			hdrs.WriteString(render.Plain(badge).WithFg(render.ColorSpam).Render(m.theme.Theme()) + "\n")
		}
	}
	if pill, color := securityPill(m.detailCrypto); pill != "" {
		hdrs.WriteString(render.Plain(pill).WithFg(color).Render(m.theme.Theme()) + "\n")
	}
	if len(m.attachments) > 0 {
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
			prefix = "⏰📎"
		}
		head := fmt.Sprintf("%s Attachments (%d): ", prefix, len(m.attachments))
		hint := fmt.Sprintf(" (Press '%s' to manage)", m.keyHint(m.screenGroup(), actAttachments))
		// One line: the names give way to the hint, since the pane below
		// lists every one of them in full.
		room := vw - runewidth.StringWidth(head) - runewidth.StringWidth(hint)
		badge := fitCells(head+fitCells(strings.Join(names, ", "), room)+hint, vw)
		hdrs.WriteString(render.Plain(badge).WithFg(render.ColorDate).Render(m.theme.Theme()) + "\n")
	}
	if note := m.headerLevelNote(); note != "" {
		hdrs.WriteString(render.Plain(note).WithFg(render.ColorDate).Render(m.theme.Theme()) + "\n")
	}
	m.renderHeaderRows(&hdrs, m.detailHeaderRows(), vw)
	return hdrs.String()
}

// buildDetailICSHeader draws one card per event the message carries. An
// invitation from Google or Outlook carries the same event twice -- an inline
// text/calendar part beside the text and HTML bodies, and an attached
// invite.ics -- so events are drawn once each, by identity, not once per part.
func (m *tuiModel) buildDetailICSHeader(vw int) string {
	var icsHeader strings.Builder
	seen := map[string]bool{}
	for _, a := range m.attachments {
		if !email.IsICSAttachment(a) {
			continue
		}
		events, err := calendar.ParseAllICSEventsData(a.Data)
		if err != nil || len(events) == 0 {
			continue
		}
		for _, ev := range events {
			key := icsEventKey(ev)
			if seen[key] {
				continue
			}
			seen[key] = true
			icsHeader.WriteString(renderDetailICSEventCard(m, ev, vw))
		}
	}
	return icsHeader.String()
}

// icsEventKey identifies an event across the copies of one invitation: its
// UID, and the occurrence a RECURRENCE-ID picks out of a series. An event
// without a UID, which RFC 5545 does not allow but senders produce, falls back
// to what a reader would call the same event: its summary and start.
func icsEventKey(ev *calendar.ICSEvent) string {
	if ev.UID != "" {
		return "uid\x00" + ev.UID + "\x00" + ev.RecurrenceID
	}
	return "event\x00" + ev.Summary + "\x00" + ev.StartStr
}

func (m *tuiModel) buildDetailSearchBody(vw int) (string, string) {
	cursorChar := ""
	if m.inDetailSearch {
		cursorChar = "█"
	}
	searchLabel := fmt.Sprintf("\n /%s%s \n", m.detailSearch, cursorChar)
	renderedSearchLabel := render.Plain(searchLabel).
		WithFg(render.ColorHighlightFg).WithBg(render.ColorBg).Render(m.theme.Theme())

	if m.detailSearch == "" {
		return renderedSearchLabel, ""
	}

	var matchedLines []string
	lowerQuery := strings.ToLower(m.detailSearch)
	for _, line := range strings.Split(m.detail, "\n") {
		if strings.Contains(strings.ToLower(line), lowerQuery) {
			matchedLines = append(matchedLines, line)
		}
	}
	if len(matchedLines) == 0 {
		return renderedSearchLabel, render.Plain("(no matches)").WithFg(render.ColorDim).Render(m.theme.Theme())
	}
	result := strings.Join(matchedLines, "\n")
	bodyCS := render.ColorReplyLinesRaw(result, vw)
	return renderedSearchLabel, bodyCS.Render(m.theme.Theme())
}

func (m *tuiModel) buildDetailBodyWithAttachments(prefixLines int, vw int) string {
	origText, quotedText := email.SplitMessageAndQuotes(m.detail)
	origCS := render.ColorReplyLinesWrap(origText, vw)
	origRendered := origCS.Render(m.theme.Theme())

	origLines := len(strings.Split(origRendered, "\n"))
	m.attachmentLineOffset = prefixLines + origLines

	attBlock := m.renderInlineAttachments(vw)
	if quotedText == "" {
		return origRendered + "\n" + attBlock
	}
	quotedCS := render.ColorQuotedReplyLinesRaw(quotedText, vw)
	quotedRendered := quotedCS.Render(m.theme.Theme())
	return origRendered + "\n" + attBlock + "\n" + quotedRendered
}

func (m *tuiModel) buildDetailContent(vw int) string {
	if vw <= 0 {
		vw = 78
	}
	hdrs := m.buildDetailHeaders(vw)
	icsHeader := m.buildDetailICSHeader(vw)

	var bodyText string
	switch {
	case m.inDetailSearch || m.detailSearch != "":
		searchLabel, searchBody := m.buildDetailSearchBody(vw)
		hdrs += searchLabel
		bodyText = searchBody
	case len(m.attachments) > 0:
		prefixLines := len(strings.Split(hdrs, "\n")) + len(strings.Split(icsHeader, "\n"))
		bodyText = m.buildDetailBodyWithAttachments(prefixLines, vw)
	default:
		bodyCS := render.ColorReplyLinesWrap(m.detail, vw)
		bodyText = bodyCS.Render(m.theme.Theme())
	}

	endBar := render.EndOfMsgGreen(vw, m.theme.Theme())
	return hdrs + "\n" + icsHeader + bodyText + "\n\n" + endBar
}

// fitCells shortens s to at most width terminal cells, ending it with an
// ellipsis when it was cut; a width too small for anything leaves "".
func fitCells(s string, width int) string {
	return terminal.Truncate(s, width)
}

// fitMiddle shortens s to width cells keeping its start and its file
// extension: the start is cut with terminal.Truncate and the extension
// follows the ellipsis. Splicing a tail of the name after the cut
// ("wit…final) (2).pdf") read as a broken different name, where the
// extension alone says what sort of file was cut.
func fitMiddle(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if terminal.Cells(s) <= width {
		return s
	}
	if ext := fileExtension(s); ext != "" && terminal.Cells(ext) < width {
		base := s[:len(s)-len(ext)]
		return terminal.Truncate(base, width-terminal.Cells(ext)) + ext
	}
	return terminal.Truncate(s, width)
}

// fileExtension is s's file extension (".pdf") when the part after the
// last dot looks like one: in the final path element, short and
// without a space. A leading dot (".pdf") is a hidden file's name, not
// an extension with an empty start.
func fileExtension(s string) string {
	dot := strings.LastIndexByte(s, '.')
	if dot <= 0 {
		return ""
	}
	ext := s[dot:]
	if strings.ContainsAny(ext, "/\\ ") || terminal.Cells(ext) > 10 {
		return ""
	}
	return ext
}

func (m *tuiModel) renderInlineAttachments(vw int) string {
	if len(m.attachments) == 0 {
		return ""
	}
	yellowBold := lipgloss.NewStyle().Foreground(lipgloss.Color("#ffd700")).Bold(true)
	yellowNormal := lipgloss.NewStyle().Foreground(lipgloss.Color("#f1fa8c"))
	activeHighlight := lipgloss.NewStyle().Foreground(lipgloss.Color("#1e1e2e")).Background(lipgloss.Color("#ffd700")).Bold(true)

	divLen := min(vw, 74)
	if divLen <= 0 {
		divLen = 60
	}
	topTitle := fmt.Sprintf("── Attachments (%d) ── [v/a: focus, Enter: open] ", len(m.attachments))
	remLen := max(2, divLen-terminal.Cells(topTitle))
	topBar := yellowBold.Render(topTitle + strings.Repeat("─", remLen))
	bottomBar := yellowBold.Render(strings.Repeat("─", divLen))

	var lines []string
	lines = append(lines, "", topBar)
	for i, att := range m.attachments {
		icon := getAttachmentIcon(att)
		num, size := fmt.Sprintf(" %d. %s", i+1, icon), fmt.Sprintf(" (%s)", formatFileSize(len(att.Data)))
		// The name gives way, never the size: two cells of marker, then the row.
		name := fitMiddle(att.Filename, vw-2-runewidth.StringWidth(num)-runewidth.StringWidth(size))
		itemStr := num + name + size
		if m.attachmentDrawer && i == m.attCursor {
			lines = append(lines, activeHighlight.Render(" >"+itemStr))
		} else {
			lines = append(lines, yellowNormal.Render("  "+itemStr))
		}
	}
	lines = append(lines, bottomBar, "")
	return strings.Join(lines, "\n")
}

func renderSplitView(m *tuiModel) string {
	width := m.width
	t := m.theme.Theme()

	availH := m.height - 2 - m.bannerLines()
	if availH < 6 {
		availH = 6
	}

	topLines := max(3, (availH-1)/2)
	bottomLines := max(3, availH-topLines-1)

	headerWidth := m.indexHeaderWidth(width)
	subjWidth := width - headerWidth

	start := m.indexStart
	end := start + topLines
	if end > len(m.emails) {
		end = len(m.emails)
	}

	indexRows := m.emailRows(start, end, width, subjWidth)
	for len(indexRows) < topLines {
		indexRows = append(indexRows, "")
	}
	topIndexStr := strings.Join(indexRows, "\n")

	// Divider line: Neomutt style. The subject is sender text: sanitize
	// it, cut it to the room the fixed framing leaves in reading
	// order, and only then reorder it for display.
	const dividerHead, dividerTail = "── [Preview: ", "] ──"
	var dividerTitle string
	if m.eIdx >= 0 && m.eIdx < len(m.emails) {
		em := m.emails[m.eIdx]
		room := max(0, width-terminal.Cells(dividerHead)-terminal.Cells(dividerTail))
		subject := email.BidiDisplay(terminal.Truncate(email.SanitizeLine(em.Subject), room))
		dividerTitle = dividerHead + subject + dividerTail
	} else {
		dividerTitle = "── [Preview] ──"
	}
	dividerTitle = terminal.Truncate(dividerTitle, max(4, width))
	divPad := max(0, width-terminal.Cells(dividerTitle))
	fullDivider := dividerTitle + strings.Repeat("─", divPad)
	dividerStr := lipgloss.NewStyle().
		Foreground(lipgloss.Color(t.Get(render.ColorBorder))).
		Bold(true).
		Render(fullDivider)

	// Bottom Viewport (Message Preview)
	vw := max(20, width-2)
	vh := bottomLines
	m.refreshDetailViewport(vw, vh)
	bottomPreviewStr := m.vp.View()

	return lipgloss.JoinVertical(lipgloss.Top, topIndexStr, dividerStr, bottomPreviewStr)
}

func renderDetailICSEventCard(m *tuiModel, ev *calendar.ICSEvent, vw int) string {
	t := m.theme.Theme()
	borderColor := t.Get(render.ColorBorder)
	boxW := min(74, max(45, vw-4))

	headerStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffd700"))
	labelStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg)))
	valStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorFg)))

	var lines []string
	lines = append(lines, headerStyle.Render("📅 CALENDAR EVENT DETAILS"))
	// Each value wraps beside its label, its later lines under its first,
	// rather than under the label as the box's own wrapping put them.
	valueRoom := boxW - 2 - len("Title:       ")
	field := func(label string, st lipgloss.Style, value string) string {
		// One sanitized line per value: the wrap and the BidiDisplay
		// below cut and reorder, but a sender's newline or tab would
		// otherwise survive into both.
		value = email.SanitizeLine(value)
		indent := strings.Repeat(" ", len(label))
		var out []string
		wrap := wrapWords
		if label == "Attendees:   " {
			wrap = wrapHeaderValue
		}
		for i, piece := range wrap(value, valueRoom) {
			lead := indent
			if i == 0 {
				lead = labelStyle.Render(label)
			}
			out = append(out, lead+st.Render(email.BidiDisplay(piece)))
		}
		return strings.Join(out, "\n")
	}

	summary := ev.Summary
	if summary == "" {
		summary = "(Untitled Event)"
	}
	lines = append(lines, field("Title:       ", valStyle.Bold(true), summary))
	lines = append(lines, field("When:        ", valStyle, formatICSEventTime(ev)))

	if ev.RRule != "" {
		recurStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#79c0ff")).Bold(true)
		lines = append(lines, field("Repeats:     ", recurStyle, formatHumanRRule(ev.RRule)))
		if nextOccs := formatNextOccurrences(ev, 2); len(nextOccs) > 0 {
			lines = append(lines, field("Next Sched:  ", valStyle, strings.Join(nextOccs, " | ")))
		}
	}
	if ev.ConferenceURL != "" {
		lines = append(lines, field("Join:        ", valStyle, ev.ConferenceURL))
	} else if strings.HasPrefix(ev.Location, "http://") || strings.HasPrefix(ev.Location, "https://") {
		lines = append(lines, field("Join:        ", valStyle, ev.Location))
	}
	if ev.Location != "" && !strings.HasPrefix(ev.Location, "http://") && !strings.HasPrefix(ev.Location, "https://") {
		lines = append(lines, field("Location:    ", valStyle, ev.Location))
	}
	if ev.Organizer != "" {
		lines = append(lines, field("Organizer:   ", valStyle, ev.Organizer))
	}
	if len(ev.Attendees) > 0 {
		attStr := strings.Join(ev.Attendees, ", ")
		attStr = terminal.Truncate(email.SanitizeLine(attStr), 46)
		lines = append(lines, field("Attendees:   ", valStyle, attStr))
	}

	// Calendar status display
	var calStatus string
	switch m.icsCheckStatus {
	case icsStatusInCalendar:
		calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#98c379")).Bold(true).Render("✔ Already in your Google Calendar (Exact match)")
	case icsStatusSimilarFound:
		warn := "⚠ Similar event found in Calendar"
		if m.icsDiscrepancy != "" {
			warn += " (" + m.icsDiscrepancy + ")"
		}
		warn += " — press '" + m.keyHint(m.screenGroup(), actAttachments) + "' → 'u' to update or 'c' to add new"
		calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#e5c07b")).Bold(true).Render(warn)
	case icsStatusNotInCalendar:
		calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#e06c75")).Bold(true).Render("✗ Not in your Google Calendar (press '" + m.keyHint(m.screenGroup(), actAttachments) + "' → 'c' to add)")
	case icsStatusChecking:
		calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#e5c07b")).Render("⏳ Checking Google Calendar...")
	case icsStatusAddedVerified:
		calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#98c379")).Bold(true).Render("✓ Added and verified in Calendar")
	case icsStatusUpdatedVerified:
		calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#98c379")).Bold(true).Render("✓ Updated and verified in Calendar")
	case icsStatusAddedWithDups:
		calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#e5c07b")).Bold(true).Render("⚠ Added (duplicate detected in Calendar)")
	case icsStatusError:
		if m.icsCheckErr != "" {
			calStatus = lipgloss.NewStyle().Foreground(lipgloss.Color("#e06c75")).Render("⚠ " + m.icsCheckErr)
		}
	}
	if calStatus != "" {
		lines = append(lines, labelStyle.Render("Calendar:    ")+calStatus)
	}

	box := lipgloss.NewStyle().
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color(borderColor)).
		Padding(0, 1).
		Width(boxW).
		Render(strings.Join(lines, "\n"))

	return box + "\n\n"
}
