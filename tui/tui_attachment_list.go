package tui

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

func (m *tuiModel) currentEmailSubject() string {
	if m.eIdx >= 0 && m.eIdx < len(m.emails) {
		return m.emails[m.eIdx].Subject
	}
	return ""
}

func (m *tuiModel) openAttachmentList() (tea.Model, tea.Cmd) {
	if len(m.emails) == 0 {
		m.openAccountOverlay()
		return m, nil
	}
	if m.attachmentOwner != "" && m.attachmentOwner != m.ownerKey(m.currentEmailID()) {
		m.attachments = nil
		m.attachmentKeys = nil
	}
	if len(m.attachments) == 0 {
		m.loadAttachmentsForCurrentEmail()
	}
	if len(m.attachments) == 0 {
		m.saveStatus = "No attachments on this message"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.attachmentListOpen = true
	m.attachmentViewerOpen = false
	m.attachmentListCursor = 0
	m.attachmentDeleted = make(map[int]bool)
	m.saveStatus = ""
	return m, nil
}

func (m *tuiModel) loadAttachmentsForCurrentEmail() {
	account, err := m.attachmentCache()
	if err != nil {
		return
	}
	msgID := m.currentEmailID()
	if msgID == "" {
		return
	}
	data, err := msg.Read(account, msgID)
	if err != nil {
		return
	}
	m.attachmentOwner, m.attachmentOriginal = m.ownerKey(msgID), sha256.Sum256(data)
	atts, _ := email.ExtractAttachments(data)
	atts = m.visibleParts(account, atts)
	if plain, html, err := email.ExtractAlternativeBodyParts(data); err == nil {
		var parts []email.Attachment
		if strings.TrimSpace(html) != "" {
			parts = append(parts, email.Attachment{
				Filename:    "message_body.html",
				ContentType: "text/html",
				Data:        []byte(html),
			})
		}
		if strings.TrimSpace(plain) != "" && strings.TrimSpace(html) != "" {
			parts = append(parts, email.Attachment{
				Filename:    "message_body.txt",
				ContentType: "text/plain",
				Data:        []byte(plain),
			})
		}
		m.attachmentKeys = append(make([]string, len(parts)), m.attachmentKeys...)
		atts = append(parts, atts...)
	}
	m.attachments = atts
}

// isLocallyViewableAttachment reports whether the read-only text viewer renders
// this attachment. Calendar invites are not shown there: they open the calendar
// modal, which shows the parsed event and can add it to the calendar.
func isLocallyViewableAttachment(att email.Attachment) bool {
	if isPDFAttachment(att) || isImageAttachment(att) {
		return false
	}
	return !email.IsICSAttachment(att) && isTextAttachment(att)
}

func (m *tuiModel) handleAttachmentListKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.attachmentViewerOpen {
		return m.handleAttachmentViewerKey(k)
	}

	s := k.String()
	switch s {
	case "esc", "q":
		if len(m.attachmentDeleted) > 0 {
			m.applyAttachmentDeletions()
		}
		m.attachmentListOpen = false
		m.attachmentViewerOpen = false
		return m, nil
	case "up", "k":
		if m.attachmentListCursor > 0 {
			m.attachmentListCursor--
		}
		return m, nil
	case "down", "j":
		if m.attachmentListCursor < len(m.attachments)-1 {
			m.attachmentListCursor++
		}
		return m, nil
	case "d":
		if m.attachmentListCursor >= 0 && m.attachmentListCursor < len(m.attachments) {
			fn := m.attachments[m.attachmentListCursor].Filename
			if fn == "message_body.html" || fn == "message_body.txt" {
				m.saveStatus = "Cannot delete message body part"
				m.saveStatusTime = time.Now()
				return m, nil
			}
		}
		m.attachmentDeleted[m.attachmentListCursor] = true
		return m, nil
	case "u":
		delete(m.attachmentDeleted, m.attachmentListCursor)
		return m, nil
	case "s":
		return m.promptSaveAttachment(m.attachmentListCursor)
	case "S":
		return m.quickSaveAttachment(m.attachmentListCursor)
	case "o", "x":
		m.openAttachmentExternally(m.attachmentListCursor, "Opened in external program: ", "Error opening: ")
		return m, nil
	case "enter":
		return m.viewOrOpenAttachment(m.attachmentListCursor)
	case "c":
		return m.addICSFromAttachmentList()
	}
	return m, nil
}

// addICSFromAttachmentList is 'c' in the attachment list: add the message's
// invitation to the calendar. The list opens on its first entry, which is
// usually the message body, so the cursor's attachment is used only when it is
// an .ics; otherwise the message's first .ics is. It opens the calendar modal,
// which shows the event and the add's progress and verdict, and starts the
// add at once rather than the modal's read-only presence check, whose answer
// could otherwise land after the add's and overwrite it.
func (m *tuiModel) addICSFromAttachmentList() (tea.Model, tea.Cmd) {
	idx := m.icsAttachmentIndex()
	if idx < 0 {
		m.saveStatus = "No calendar (.ics) attachment on this message"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.attachmentListCursor = idx
	m.viewOrOpenAttachment(idx)
	if m.icsEvent == nil {
		return m, nil
	}
	m.icsCheckStatus = icsStatusAdding
	m.icsAddStatus = "Adding to Google Calendar & verifying..."
	return m, m.cmdAddICSCalendar(m.icsData)
}

// icsAttachmentIndex is the attachment 'c' acts on: the one under the list's
// cursor if it is an .ics, else the first .ics, else -1.
func (m *tuiModel) icsAttachmentIndex() int {
	if c := m.attachmentListCursor; c >= 0 && c < len(m.attachments) && email.IsICSAttachment(m.attachments[c]) {
		return c
	}
	for i, att := range m.attachments {
		if email.IsICSAttachment(att) {
			return i
		}
	}
	return -1
}

func (m *tuiModel) handleAttachmentViewerKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := k.String()
	switch s {
	case "esc", "q":
		m.attachmentViewerOpen = false
		return m, nil
	case "up", "k":
		m.attachmentViewerVp.ScrollUp(1)
		return m, nil
	case "down", "j":
		m.attachmentViewerVp.ScrollDown(1)
		return m, nil
	case "pgup":
		m.attachmentViewerVp.HalfPageUp()
		return m, nil
	case "pgdown":
		m.attachmentViewerVp.HalfPageDown()
		return m, nil
	case "s":
		return m.promptSaveAttachment(m.attachmentListCursor)
	case "S":
		return m.quickSaveAttachment(m.attachmentListCursor)
	case "o", "x":
		m.openAttachmentExternally(m.attachmentListCursor, "Opened in external program: ", "Error opening: ")
		return m, nil
	}
	return m, nil
}

func (m *tuiModel) promptSaveAttachment(idx int) (tea.Model, tea.Cmd) {
	if idx < 0 || idx >= len(m.attachments) {
		return m, nil
	}
	m.openAttachmentSaveDialog(m.attachments[idx])
	return m, nil
}

func (m *tuiModel) quickSaveAttachment(idx int) (tea.Model, tea.Cmd) {
	if idx < 0 || idx >= len(m.attachments) {
		return m, nil
	}
	m.saveStatus = m.saveAttachment(m.attachments[idx], "Quick-saved to")
	m.saveStatusTime = time.Now()
	return m, nil
}

func (m *tuiModel) viewOrOpenAttachment(idx int) (tea.Model, tea.Cmd) {
	if idx < 0 || idx >= len(m.attachments) {
		return m, nil
	}
	att := m.attachments[idx]
	if email.IsICSAttachment(att) {
		// An .ics attachment opens the calendar modal, which shows the parsed
		// event and can add it to the calendar. That modal is a sibling overlay
		// to this list, and the list is consulted first by both the key and the
		// render dispatcher, so the list must close or the modal is unreachable
		// and 'c' never arrives.
		m.attachmentListOpen = false
		m.attachmentViewerOpen = false
		m.attCursor = idx
		return m.openICSViewer(att)
	}
	if isLocallyViewableAttachment(att) {
		m.attachmentViewerOpen = true
		vw := max(20, m.width-4)
		vh := max(5, m.height-6)
		m.attachmentViewerVp = viewport.New(vw, vh)
		m.attachmentViewerVp.SetContent(renderCodeAttachmentPreview(att, vw))
		return m, nil
	}

	m.openAttachmentExternally(idx, "Opened in external viewer: ", "Error opening: ")
	return m, nil
}

// openAttachmentExternally writes attachments[idx] to a temp file and hands it
// to the system opener. openedPrefix and errorPrefix label the status line.
func (m *tuiModel) openAttachmentExternally(idx int, openedPrefix, errorPrefix string) {
	if idx < 0 || idx >= len(m.attachments) {
		return
	}
	att := m.attachments[idx]
	tmpFile, err := writeTempAttachment(att)
	if err == nil {
		err = m.openAttachmentFile(att, tmpFile)
	}
	if err != nil {
		m.saveStatus = errorPrefix + err.Error()
	} else {
		m.saveStatus = openedPrefix + att.Filename
	}
	m.saveStatusTime = time.Now()
}

func (m *tuiModel) renderAttachmentListView() string {
	if m.attachmentViewerOpen {
		return m.renderAttachmentViewer()
	}
	return m.renderAttachmentListMenu()
}

func (m *tuiModel) syncAttachmentViewerViewport() {
	vw := max(20, m.width-4)
	if m.attachmentViewerVp.Width != vw {
		m.attachmentViewerVp.Width = vw
		if m.attachmentListCursor >= 0 && m.attachmentListCursor < len(m.attachments) {
			att := m.attachments[m.attachmentListCursor]
			m.attachmentViewerVp.SetContent(renderCodeAttachmentPreview(att, vw))
		}
	}
}

func (m *tuiModel) renderAttachmentViewer() string {
	m.syncAttachmentViewerViewport()
	t := m.theme.Theme()
	bg := lipgloss.Color("#1a1a35")
	boxW := max(20, m.width)

	headerStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("#2a2a55")).
		Foreground(lipgloss.Color("#ffd700")).
		Bold(true).
		Padding(0, 1)

	attName := ""
	attSize := 0
	if m.attachmentListCursor >= 0 && m.attachmentListCursor < len(m.attachments) {
		attName = m.attachments[m.attachmentListCursor].Filename
		attSize = len(m.attachments[m.attachmentListCursor].Data)
	}

	subj := email.BidiDisplay(terminal.Truncate(email.SanitizeLine(m.currentEmailSubject()), 30))
	headerText := fmt.Sprintf("Folder: %s | Message: %s | Attachment: %s (%s)",
		m.currentF, subj, attName, formatFileSize(attSize))
	headerText = terminal.Truncate(headerText, max(1, boxW-2))

	header := headerStyle.Render(headerText)
	div := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorBorder))).
		Render(strings.Repeat("─", boxW))

	dimStyle := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color(t.Get(render.ColorDate)))
	keyStyle := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("#ffd700")).Bold(true)

	footer := fitHints(m.width-1, "  |  ", []string{
		keyStyle.Render("[Esc/q] Back to list"),
		keyStyle.Render("[s] Save to disk"),
		keyStyle.Render("[S] Quick save"),
		keyStyle.Render("[o] Open external"),
		dimStyle.Render("[j/k] Scroll"),
	})
	footer = markHints(footer, attachmentListHints...)

	height := max(1, m.height-m.errorBannerRows())
	var lines []string
	// The body gets what the header, the rules and the footer rows leave.
	m.attachmentViewerVp.Height = max(3, height-5-strings.Count(footer, "\n"))
	status := ""
	if m.saveStatusFresh() {
		statusStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#88c0d0")).Bold(true)
		status = statusStyle.Render(terminal.Truncate("  "+email.SanitizeLine(m.saveStatus), max(1, boxW)))
	}
	lines = append(lines, header, div, m.attachmentViewerVp.View(), div, status, footer)
	content := strings.Join(lines, "\n")
	return lipgloss.NewStyle().Background(bg).Width(m.width).Height(height).Render(content)
}

// attachmentColumns are the widths the attachment list's columns take
// at the model's width: the name column, which takes the leftover width
// (measured from the widest row prefix, so the name field is one width
// for every row), the size and MIME columns, and the room a [HIDDEN]
// badge needs when any row carries one. Below 72 columns the MIME
// column is dropped so no row wraps.
func (m *tuiModel) attachmentColumns() (nameW, sizeW, mimeW, delW int, showMime bool) {
	showMime = m.width >= 72
	iconW := 0
	for i, att := range m.attachments {
		sizeW = max(sizeW, terminal.Cells(formatFileSize(len(att.Data))))
		mime := att.ContentType
		if mime == "" {
			mime = "application/octet-stream"
		}
		mimeW = max(mimeW, terminal.Cells(mime))
		iconW = max(iconW, terminal.Cells(strings.TrimSpace(getAttachmentIcon(att))))
		if m.attachmentDeleted[i] {
			delW = terminal.Cells(" [HIDDEN]")
		}
	}
	if mimeW > 22 {
		mimeW = 22
	}
	suffixW := 1 + sizeW + delW
	if showMime {
		suffixW += 3 + mimeW
	}
	// Zone prefix, cursor, widest row number, ". ", "[", icon, "] ".
	prefixW := 2 + 2 + terminal.Cells(strconv.Itoa(len(m.attachments))) + 2 + 1 + iconW + 2
	nameW = max(1, m.width-prefixW-suffixW)
	return nameW, sizeW, mimeW, delW, showMime
}

func (m *tuiModel) renderAttachmentListMenu() string {
	t := m.theme.Theme()
	bg := lipgloss.Color("#1a1a35")
	boxW := max(20, m.width)

	headerStyle := lipgloss.NewStyle().
		Background(lipgloss.Color("#2a2a55")).
		Foreground(lipgloss.Color("#ffd700")).
		Bold(true).
		Padding(0, 1)

	subjRoom := 40
	titleHead := fmt.Sprintf("📎 ATTACHMENTS & PARTS (%d) — Message: ", len(m.attachments))
	if m.width > 0 {
		subjRoom = max(1, m.width-2-terminal.Cells(titleHead))
	}
	subj := email.BidiDisplay(terminal.Truncate(email.SanitizeLine(m.currentEmailSubject()), subjRoom))
	header := headerStyle.Render(titleHead + subj)

	div := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorBorder))).
		Render(strings.Repeat("─", boxW))

	height := max(1, m.height-m.errorBannerRows())
	dimStyle := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color(t.Get(render.ColorDate)))
	keyStyle := lipgloss.NewStyle().Background(bg).Foreground(lipgloss.Color("#ffd700")).Bold(true)

	footer := fitHints(m.width-1, "  |  ", []string{
		keyStyle.Render("[Enter] View"),
		keyStyle.Render("[o/x] Open ext"),
		keyStyle.Render("[c] Add to calendar"),
		keyStyle.Render("[s] Save to disk"),
		keyStyle.Render("[S] Quick save"),
		keyStyle.Render("[d] Hide"),
		keyStyle.Render("[u] Keep"),
		dimStyle.Render("[j/k] Navigate"),
		dimStyle.Render("[Esc/q] Back"),
	})
	footer = markHints(footer, attachmentListHints...)
	footerRows := strings.Count(footer, "\n") + 1

	var lines []string
	lines = append(lines, header, div, "")

	nameW, sizeW, mimeW, _, showMime := m.attachmentColumns()
	availH := max(1, height-6-footerRows)
	if len(m.attachments) > availH && availH > 1 {
		availH--
	}
	for i, att := range m.attachments {
		if i >= availH {
			lines = append(lines, fmt.Sprintf("  ... (+%d more attachments)", len(m.attachments)-availH))
			break
		}

		cursor := "  "
		isCursor := i == m.attachmentListCursor
		if isCursor {
			cursor = "▶ "
		}

		icon := getAttachmentIcon(att)
		sizeStr := formatFileSize(len(att.Data))
		mimeStr := att.ContentType
		if mimeStr == "" {
			mimeStr = "application/octet-stream"
		}

		delBadge := ""
		if m.attachmentDeleted[i] {
			delBadge = " " + lipgloss.NewStyle().Foreground(lipgloss.Color("#e06c75")).Bold(true).Render("[HIDDEN]")
		}

		prefix := fmt.Sprintf("%s%d. [%s] ", cursor, i+1, strings.TrimSpace(icon))
		name := terminal.Pad(fitMiddle(att.Filename, nameW), nameW)
		sizePart := strings.Repeat(" ", max(0, sizeW-terminal.Cells(sizeStr))) + sizeStr
		rowText := prefix + name + " " + sizePart
		if showMime {
			rowText += "   " + terminal.Fit(mimeStr, mimeW)
		}
		rowText += delBadge

		if isCursor {
			rowText = lipgloss.NewStyle().
				Background(lipgloss.Color(t.Get(render.ColorHighlightBg))).
				Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg))).
				Bold(true).
				Render(rowText)
		} else {
			rowText = lipgloss.NewStyle().
				Foreground(lipgloss.Color(t.Get(render.ColorFg))).
				Render(rowText)
		}

		lines = append(lines, rowZone(frameAttList, i, 0, "  "+rowText))
	}

	for len(lines) < height-3-footerRows {
		lines = append(lines, "")
	}

	if m.saveStatusFresh() {
		statusStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#88c0d0")).Bold(true)
		lines = append(lines, statusStyle.Render(terminal.Truncate("  "+email.SanitizeLine(m.saveStatus), max(1, m.width))))
	} else {
		lines = append(lines, "")
	}

	lines = append(lines, div)

	lines = append(lines, footer)
	content := strings.Join(lines, "\n")
	return lipgloss.NewStyle().Background(bg).Width(m.width).Height(height).Render(content)
}

// attachmentListHints are the clickable hints of the attachment list and
// its viewer. The longer of two labels sharing a start comes first.
var attachmentListHints = []hint{
	{"[Enter] View", "enter"}, {"[o/x] Open ext", "o"}, {"[o] Open external", "o"},
	{"[c] Add to calendar", "c"},
	{"[s] Save to disk", "s"}, {"[S] Quick save", "S"}, {"[d] Hide", "d"}, {"[u] Keep", "u"},
	{"[Esc/q] Back to list", "esc"}, {"[Esc/q] Back", "esc"},
}
