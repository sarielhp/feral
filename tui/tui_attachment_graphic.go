package tui

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/terminal"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/charmbracelet/lipgloss"
)

func isImageAttachment(att email.Attachment) bool {
	ext := strings.ToLower(filepath.Ext(att.Filename))
	ct := strings.ToLower(att.ContentType)
	switch ext {
	case ".png", ".jpg", ".jpeg", ".jpe", ".jfif", ".gif", ".webp", ".bmp", ".tiff", ".tif", ".ico", ".svg", ".avif", ".heic", ".heif":
		return true
	}
	if strings.HasPrefix(ct, "image/") {
		return true
	}
	if len(att.Data) >= 8 {
		if bytes.HasPrefix(att.Data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
			return true
		}
		if bytes.HasPrefix(att.Data, []byte{0xff, 0xd8, 0xff}) {
			return true
		}
		if bytes.HasPrefix(att.Data, []byte("GIF87a")) || bytes.HasPrefix(att.Data, []byte("GIF89a")) {
			return true
		}
		if len(att.Data) >= 12 && bytes.HasPrefix(att.Data, []byte("RIFF")) && bytes.Equal(att.Data[8:12], []byte("WEBP")) {
			return true
		}
		if bytes.HasPrefix(att.Data, []byte{'B', 'M'}) {
			return true
		}
	}
	return false
}

func renderICSAttachmentPreview(m *tuiModel, att email.Attachment, width int) string {
	events, err := calendar.ParseAllICSEventsData(att.Data)
	if err != nil || len(events) == 0 {
		return lipgloss.NewStyle().Foreground(lipgloss.Color("#e06c75")).Render("(Failed to parse calendar event: " + att.Filename + ")")
	}

	t := m.theme.Theme()
	labelStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg)))
	valStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorFg)))
	secHdrStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#ffd700"))
	borderStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#6272a4"))

	// field is one labelled value wrapped to the pane width by words,
	// its later lines under the value column: unwrapped, a long value
	// ran past the pane and the viewport cut it mid-word.
	field := func(label string, style lipgloss.Style, value string) string {
		indent := strings.Repeat(" ", terminal.Cells(label))
		wrap := wrapWords
		if label == "Attendees:   " {
			wrap = wrapHeaderValue
		}
		var out []string
		for i, piece := range wrap(email.SanitizeLine(value), max(1, width-terminal.Cells(label))) {
			lead := indent
			if i == 0 {
				lead = labelStyle.Render(label)
			}
			out = append(out, lead+style.Render(email.BidiDisplay(piece)))
		}
		return strings.Join(out, "\n") + "\n"
	}

	var sb strings.Builder
	for idx, ev := range events {
		if idx > 0 {
			sb.WriteString("\n" + borderStyle.Render(strings.Repeat("─", min(width, 60))) + "\n\n")
		}

		summary := ev.Summary
		if summary == "" {
			summary = "(Untitled Event)"
		}

		const eventHead = "📅 EVENT: "
		for i, piece := range wrapWords(email.SanitizeLine(summary), max(1, width-terminal.Cells(eventHead))) {
			lead := strings.Repeat(" ", terminal.Cells(eventHead))
			if i == 0 {
				lead = eventHead
			}
			sb.WriteString(secHdrStyle.Render(lead+email.BidiDisplay(piece)) + "\n")
		}
		sb.WriteString("\n")
		sb.WriteString(field("When:        ", valStyle.Bold(true), formatICSEventTime(ev)))

		if ev.RRule != "" {
			recurStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#79c0ff")).Bold(true)
			sb.WriteString(field("Repeats:     ", recurStyle, formatHumanRRule(ev.RRule)))
			if nextOccs := formatNextOccurrences(ev, 2); len(nextOccs) > 0 {
				sb.WriteString(field("Next Sched:  ", valStyle, strings.Join(nextOccs, " | ")))
			}
		}

		switch {
		case ev.ConferenceURL != "":
			joinStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#50fa7b")).Underline(true)
			sb.WriteString(field("Join:        ", joinStyle, ev.ConferenceURL))
		case strings.HasPrefix(ev.Location, "http://") || strings.HasPrefix(ev.Location, "https://"):
			joinStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("#50fa7b")).Underline(true)
			sb.WriteString(field("Join:        ", joinStyle, ev.Location))
		case ev.Location != "":
			sb.WriteString(field("Location:    ", valStyle, ev.Location))
		}

		if ev.Organizer != "" {
			sb.WriteString(field("Organizer:   ", valStyle, ev.Organizer))
		}

		if len(ev.Attendees) > 0 {
			attStr := strings.Join(ev.Attendees, ", ")
			sb.WriteString(field("Attendees:   ", valStyle, attStr))
		}

		if ev.Description != "" {
			sb.WriteString("\n" + labelStyle.Render("Description:") + "\n")
			sb.WriteString(valStyle.Render(icsDescriptionText(ev.Description, max(10, width-2))) + "\n")
		}
	}

	return strings.TrimRight(sb.String(), "\n")
}

func renderCodeAttachmentPreview(att email.Attachment, width int) string {
	if len(att.Data) == 0 {
		return "(Empty file)"
	}

	batBin := "batcat"
	if _, err := exec.LookPath("batcat"); err != nil {
		if _, err2 := exec.LookPath("bat"); err2 == nil {
			batBin = "bat"
		} else {
			batBin = ""
		}
	}

	if batBin != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, batBin, "--color=always", "--paging=never", fmt.Sprintf("--file-name=%s", email.SanitizeFilename(att.Filename)), fmt.Sprintf("--terminal-width=%d", max(20, width)))
		// The attachment is sender bytes: sanitize before bat sees it, so
		// bat's own colouring is the only escape output there is. Its
		// output is bat's styling, not the sender's, and is left alone.
		cmd.Stdin = bytes.NewReader([]byte(email.SanitizeText(string(att.Data))))
		out, err := cmd.Output()
		if err == nil && len(out) > 0 {
			return strings.TrimRight(string(out), "\r\n")
		}
	}

	return email.SanitizeText(string(att.Data))
}

func getPreviewIconAndType(att email.Attachment) (string, string) {
	ext := strings.ToLower(filepath.Ext(att.Filename))
	switch {
	case isPDFAttachment(att):
		return "📕 ", "PDF Document"
	case isImageAttachment(att):
		return "🖼️ ", "Image"
	case email.IsICSAttachment(att):
		return "📅 ", "Calendar Event"
	case ext == ".py":
		return "🐍 ", "Python Source"
	case ext == ".go":
		return "🔷 ", "Go Source"
	case ext == ".rs":
		return "🦀 ", "Rust Source"
	case ext == ".rb":
		return "💎 ", "Ruby Source"
	case ext == ".sh" || ext == ".bash":
		return "🐚 ", "Shell Script"
	case ext == ".json" || ext == ".yaml" || ext == ".yml" || ext == ".toml":
		return "⚙️ ", "Config File"
	case isTextAttachment(att):
		return "📄 ", "Source Code"
	default:
		return "📎 ", "Attachment"
	}
}

func renderRightGraphicPane(m *tuiModel, att email.Attachment, width int, height int) string {
	t := m.theme.Theme()
	borderColor := t.Get(render.ColorBorder)
	if m.rightPaneFocus {
		borderColor = "#ffd700"
	}
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(t.Get(render.ColorHighlightFg)))
	dimStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorDate)))
	valStyle := lipgloss.NewStyle().Foreground(lipgloss.Color(t.Get(render.ColorFg)))

	icon, typeName := getPreviewIconAndType(att)

	focusHint := "[p: hide, Tab: focus]"
	if m.rightPaneFocus {
		focusHint = "[FOCUSED: j/k scroll, p/Esc hide, Tab return]"
		titleStyle = titleStyle.Foreground(lipgloss.Color("#ffd700"))
	}

	graphicH := max(4, height-2)
	graphicW := max(10, width-3)

	size := "(" + formatFileSize(len(att.Data)) + ")"
	// The filename gives way first (fitMiddle keeps its extension), so
	// the title line itself fits the pane.
	filename := fitMiddle(att.Filename, max(1, graphicW-terminal.Cells(icon+typeName+": "+size+" ")))
	title := titleStyle.Render(icon+typeName+": ") + valStyle.Bold(true).Render(filename) + " " + dimStyle.Render(size)
	// The hint is kept whole: on the title line when it fits there,
	// on its own line when it does not -- never wrapped inside the
	// brackets ("[p: hide, Tab:" / "focus]").
	var header string
	if terminal.Cells(icon+typeName+": "+filename+" "+size+" "+focusHint) <= graphicW {
		header = title + " " + dimStyle.Render(focusHint)
	} else {
		header = title + "\n" + dimStyle.Render(focusHint)
	}

	if m.rightVp.Width != graphicW || m.rightVp.Height != graphicH || m.rightVpAttFilename != att.Filename {
		var content string
		switch {
		case email.IsICSAttachment(att):
			content = renderICSAttachmentPreview(m, att, graphicW)
		case isTextAttachment(att):
			content = renderCodeAttachmentPreview(att, graphicW)
		default:
			content = dimStyle.Render("(No preview available)")
		}
		m.rightVp = viewport.New(graphicW, graphicH)
		m.rightVp.SetContent(content)
		m.rightVpAttFilename = att.Filename
	}

	paneBody := lipgloss.JoinVertical(lipgloss.Left,
		header,
		m.rightVp.View(),
	)

	vBorder := lipgloss.Border{
		Left: "│",
	}

	return lipgloss.NewStyle().
		Width(width - 1).
		Height(height).
		BorderStyle(vBorder).
		BorderLeft(true).
		BorderTop(false).
		BorderRight(false).
		BorderBottom(false).
		BorderForeground(lipgloss.Color(borderColor)).
		PaddingLeft(1).
		Render(paneBody)
}
