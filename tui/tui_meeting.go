package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/llm"

	tea "github.com/charmbracelet/bubbletea"
)

// The meeting action (C) asks the LLM whether the open message proposes a
// meeting at a specific time and, if it does, writes that meeting as an .ics
// file and opens it in the calendar viewer -- the one an invitation opens
// in, which saves it (s, S), opens it in another program (o) or adds it to
// Google Calendar (a). Nothing is written until the user asks there.

// loadReadingMeeting is the busy notice while the model reads the message.
// Esc hides it like any read, and the answer is then dropped.
const loadReadingMeeting = "Looking for a meeting time with the LLM..."

// extractMeeting is the model call, a seam the state-machine walk and the
// tests replace: the walk presses C.
var extractMeeting = llm.ExtractMeeting

type meetingFoundMsg struct {
	id       email.ID
	filename string
	ics      []byte
	err      error
}

// meetingToICS starts reading the current message for a meeting time.
func (m *tuiModel) meetingToICS() (tea.Model, tea.Cmd) {
	targetID := m.currentEmailID()
	if targetID == "" {
		return m, nil
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil || cfg.LLM.Endpoint == "" {
		m.err = fmt.Errorf("LLM not configured. Run 'tools/setup_local_llm' or 'feral config set llm_endpoint <url>'")
		m.showError = true
		return m, nil
	}
	// The model is sent the message, and a --read-only session sends
	// nothing to the LLM (as with F4).
	if m.isAccountReadOnly() {
		m.err = fmt.Errorf("--read-only sends nothing to the LLM, so no meeting can be read from this message")
		m.showError = true
		return m, nil
	}
	m.meetingWaitID = targetID
	m.showLoad = loadReadingMeeting
	m.showError = false
	m.err = nil
	llmCfg, client := cfg.LLM, m.client
	return m, func() tea.Msg {
		lm, err := readMessageForLLMFrom(client, targetID)
		if err != nil {
			return meetingFoundMsg{id: targetID, err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		sent, _ := mail.ParseDate(lm.date)
		mt, err := extractMeeting(ctx, llmCfg, llm.MeetingSource{
			From: lm.from, Subject: lm.subject, Sent: sent, Body: lm.body, Zone: readerZone(),
		})
		if err != nil {
			return meetingFoundMsg{id: targetID, err: err}
		}
		filename, data, err := meetingICS(mt, lm, targetID)
		return meetingFoundMsg{id: targetID, filename: filename, ics: data, err: err}
	}
}

// meetingICS writes the meeting as a calendar file. Its UID is derived from
// the message and the start, so reading the same message twice gives the
// same event, which the calendar check then finds already added. The file
// name is built here from the date alone, never from the model's text: it
// becomes a path when the viewer saves it.
func meetingICS(mt llm.Meeting, lm llmMessage, id email.ID) (string, []byte, error) {
	ref := lm.messageID
	if ref == "" {
		ref = string(id)
	}
	sum := sha256.Sum256([]byte(ref + "\x00" + mt.Start.UTC().Format(time.RFC3339)))
	uid := hex.EncodeToString(sum[:16]) + "@feral.meeting"

	var desc strings.Builder
	if lm.subject != "" {
		fmt.Fprintf(&desc, "From the message: %s\n", lm.subject)
	}
	if lm.from != "" {
		fmt.Fprintf(&desc, "Sent by: %s\n", lm.from)
	}
	if mt.Quote != "" {
		fmt.Fprintf(&desc, "\n\"%s\"\n", mt.Quote)
	}
	title := mt.Title
	if title == "" {
		title = email.StripSubjectPrefix(lm.subject)
	}
	data, err := calendar.BuildEvent(calendar.EventSpec{
		UID: uid, Title: title, Start: mt.Start, End: mt.End,
		Location: mt.Location, Description: desc.String(),
	})
	if err != nil {
		return "", nil, err
	}
	filename := "meeting-" + mt.Start.In(readerZone()).Format("2006-01-02-1504") + ".ics"
	return filename, data, nil
}

// handleMeetingFound opens the viewer on the meeting, unless the user has
// dismissed the wait (dismissLoad forgets it), asked about another message
// or moved off this one since. It does not ask whether the busy notice is
// still up: a mail check landing meanwhile takes that down (endFetchLoad),
// and the answer would vanish with it.
func (m *tuiModel) handleMeetingFound(msg meetingFoundMsg) (tea.Model, tea.Cmd) {
	if msg.id != m.meetingWaitID {
		return m, nil
	}
	m.meetingWaitID = ""
	if m.showLoad == loadReadingMeeting {
		m.showLoad = ""
	}
	if m.currentEmailID() != msg.id {
		return m, nil
	}
	if errors.Is(msg.err, llm.ErrNoMeeting) {
		return m, m.showNotice("No specific meeting time is proposed in this message")
	}
	if msg.err != nil {
		m.err = fmt.Errorf("reading a meeting time: %w", msg.err)
		m.showError = true
		return m, nil
	}
	return m.openICSViewer(email.Attachment{Filename: msg.filename, Data: msg.ics})
}
