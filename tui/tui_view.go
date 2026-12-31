package tui

import (
	zone "github.com/lrstanley/bubblezone"
	"strings"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/lipgloss"
)

func (m *tuiModel) renderLoadingOverlay() string {
	if m.mode == modeCompose && m.compose != nil && m.compose.sending {
		return renderSendingDialog(m.width, m.height, m.compose)
	}
	if m.showLoad == "Downloading..." {
		return renderDownloadingDialog(m.width, m.height)
	}
	if m.loadIsMutation() {
		return renderMutationDialog(m.width, m.height, m.showLoad, m.loadEscNoted)
	}
	return lipgloss.NewStyle().Width(m.width).Height(max(1, m.height)).
		Align(lipgloss.Center, lipgloss.Center).Bold(true).Render(m.showLoad)
}

func (m *tuiModel) resolveViewableAttachment() *email.Attachment {
	if m.hideRightPane {
		return nil
	}
	for i := range m.attachments {
		if email.IsICSAttachment(m.attachments[i]) {
			return &m.attachments[i]
		}
	}
	return nil
}

func (m *tuiModel) renderDetailView(topBar string) string {
	width := m.width
	viewableAtt := m.resolveViewableAttachment()
	isWideSplit := width >= 100 && viewableAtt != nil
	leftWidth := width
	rightWidth := 0
	if isWideSplit {
		leftWidth = width / 2
		rightWidth = width - leftWidth
	}

	var selectedLine string
	if m.eIdx >= 0 && m.eIdx < len(m.emails) {
		sel := m.emails[m.eIdx]
		m.selectedRow = m.listView().Row(sel, leftWidth, emailRowNumber(sel, m.eIdx), render.RowStyle{
			Highlight: true, Ghosted: m.isPending(m.rowKey(sel)), Tagged: m.isTagged(m.rowKey(sel)),
		})
		selectedLine = m.selectedRow.Render(m.theme.Theme())
	}
	vh := max(5, m.height-2-m.bannerLines())
	vw := max(20, leftWidth-2)
	m.refreshDetailViewport(vw, vh)
	viewportStr := m.vp.View()

	var bodyParts []string
	if selectedLine != "" {
		bodyParts = append(bodyParts, selectedLine)
	}
	bodyParts = append(bodyParts, viewportStr)
	leftBodyStr := strings.Join(bodyParts, "\n")

	bodyStr := leftBodyStr
	if isWideSplit {
		rightPane := renderRightGraphicPane(m, *viewableAtt, rightWidth, vh+1)
		bodyStr = lipgloss.JoinHorizontal(lipgloss.Top, leftBodyStr, rightPane)
	}
	if m.menuOpen {
		bodyStr = overlayMenuOnBody(m, bodyStr)
	}

	var parts []string
	if topBar != "" {
		parts = append(parts, topBar)
	}
	parts = append(parts, bodyStr)
	return m.withBanners(strings.Join(parts, "\n"))
}

// refreshDetailViewport rebuilds the detail viewport when its size changed or
// its content is stale, so callers can render it unconditionally afterwards.
func (m *tuiModel) refreshDetailViewport(vw, vh int) {
	if !m.detailVpDirty && m.vp.Width == vw && m.vp.Height == vh {
		return
	}
	m.vp.SetContent(m.buildDetailContent(vw))
	m.vp.Width = vw
	m.vp.Height = vh
	m.detailVpDirty = false
}

func (m *tuiModel) renderIndexView(topBar string) string {
	var parts []string
	if topBar != "" {
		parts = append(parts, topBar)
	}
	var bodyStr string
	if m.splitPreview && len(m.emails) > 0 {
		bodyStr = renderSplitView(m)
	} else {
		bodyStr = renderIndex(m)
	}
	// The move picker's rows cover the list body's bottom rows, above
	// the prompt on the bottom line: nothing shifts, and a notice waits
	// under the picker while the prompt is open (withBanners draws none
	// then), to take the bottom line once it closes.
	if m.inMovePrompt {
		bodyStr = m.coverWithMovePicker(bodyStr)
	}
	if m.attachmentDrawer {
		bodyStr = strings.Join([]string{bodyStr, renderAttachmentDrawer(m)}, "\n")
	}
	if m.menuOpen {
		bodyStr = overlayMenuOnBody(m, bodyStr)
	}
	parts = append(parts, bodyStr)
	return m.withBanners(strings.Join(parts, "\n"))
}

// View is the screen, with the clickable zones recorded and their markers
// removed; see tui_mouse.go.
func (m *tuiModel) View() string {
	m.lastFrame = zone.Scan(clipToHeight(m.withSentToast(m.view()), m.height))
	return m.lastFrame
}

// clipToHeight drops lines from the bottom of a view taller than h, keeping
// the top bar on line 0, where the clickable zones were recorded. Dropping
// from the top hid the top bar behind a multi-line banner.
func clipToHeight(s string, h int) string {
	if h <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= h {
		return s
	}
	return strings.Join(lines[:h], "\n")
}

func (m *tuiModel) view() string {
	if !m.showSummary {
		m.summaryShown = "" // reopened, the summary starts at its top
	}
	if m.done {
		return ""
	}
	// The top layer of screen_layers.go, the one handleKey gives keys to.
	l := m.drawnLayer()
	m.frameKind = l.frame
	return l.draw(m)
}

// renderBaseScreen draws the non-modal screen: the index or detail view under
// its top bar. Modals dim this and composite themselves on top, so it must not
// consult any overlay state.
func (m *tuiModel) renderBaseScreen() string {
	topBar := renderTopBar(m)
	if m.triageOpen {
		return m.renderTriageView(topBar)
	}
	if m.mode == modeDetail {
		return m.renderDetailView(topBar)
	}
	return m.renderIndexView(topBar)
}

// renderBaseForOverlay renders the screen beneath a dimmed overlay exactly
// as it is drawn without the overlay: its bottom line stays visible and its
// list keeps the row count it has when no overlay covers it.
func (m *tuiModel) renderBaseForOverlay() string {
	prev := m.overlayBase
	m.overlayBase = true
	defer func() { m.overlayBase = prev }()
	return m.renderBaseScreen()
}
