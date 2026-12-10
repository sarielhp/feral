package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/llm"
	"github.com/sarielhp/feral/mailclient"
)

// meetingModel is a list holding one message that proposes a meeting, in an
// account with an LLM endpoint, with the model call replaced by reply.
func meetingModel(t *testing.T, readOnly bool, reply func(llm.MeetingSource) (llm.Meeting, error)) (*tuiModel, *[]llm.MeetingSource) {
	t.Helper()
	raw := "From: Ann <ann@work.example>\r\nTo: me@work.example\r\nSubject: Re: thesis\r\n" +
		"Message-ID: <m1@work.example>\r\nDate: Thu, 10 Dec 2026 09:30:00 +0000\r\n" +
		"Content-Type: text/plain\r\n\r\nHow about Tuesday at 3pm in my office?\r\n"
	client := &mailclient.MockMailClient{
		RawMessages: map[email.ID][]byte{"m1": []byte(raw)},
		Cfg: &cfg_g.Config{
			Paths:           cfg_g.Paths{ConfigDir: t.TempDir()},
			SelectedAccount: "work",
			ReadOnly:        readOnly,
			LLM:             cfg_g.LLMConfig{Endpoint: "http://127.0.0.1:1"},
			Accounts:        []cfg_acc.AccountConfig{{Name: "work", Username: "me@work.example"}},
		},
	}
	calls := &[]llm.MeetingSource{}
	previous := extractMeeting
	extractMeeting = func(_ context.Context, _ cfg_g.LLMConfig, src llm.MeetingSource) (llm.Meeting, error) {
		*calls = append(*calls, src)
		return reply(src)
	}
	t.Cleanup(func() { extractMeeting = previous })

	m := newTuiModel(client, "INBOX", nil)
	m.mode = modeIndex
	m.currentF = "INBOX"
	m.rawEmails = []email.Email{{ID: "m1", Subject: "Re: thesis", FromRaw: "Ann <ann@work.example>", EmailDate: time.Now()}}
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "m1"
	m.width, m.height = 120, 40
	return m, calls
}

func meetingKey(t *testing.T, m *tuiModel, key string) (*tuiModel, tea.Cmd) {
	t.Helper()
	k := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
	if key == "esc" {
		k = tea.KeyMsg{Type: tea.KeyEsc}
	}
	res, cmd := m.Update(k)
	return res.(*tuiModel), cmd
}

var thesisStart = time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)

func thesisMeeting(llm.MeetingSource) (llm.Meeting, error) {
	return llm.Meeting{Title: "Thesis chat", Start: thesisStart, End: thesisStart.Add(time.Hour),
		Location: "Ann's office", Quote: "Tuesday at 3pm"}, nil
}

func TestMeetingKeyOpensTheICSViewer(t *testing.T) {
	m, calls := meetingModel(t, false, thesisMeeting)
	m, cmd := meetingKey(t, m, "C")
	if m.showLoad != loadReadingMeeting || cmd == nil {
		t.Fatalf("C did not start reading: load %q", m.showLoad)
	}
	res, _ := m.Update(cmd())
	m = res.(*tuiModel)
	if len(*calls) != 1 {
		t.Fatalf("model called %d times", len(*calls))
	}
	src := (*calls)[0]
	if !src.Sent.Equal(time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)) || !strings.Contains(src.Body, "Tuesday at 3pm") {
		t.Errorf("model was handed %+v", src)
	}
	if !m.icsModalOpen || m.keyScreen() != scrICS {
		t.Fatalf("viewer not open; screen %s, err %v", m.keyScreen(), m.err)
	}
	if m.icsEvent == nil || m.icsEvent.Summary != "Thesis chat" || !m.icsEvent.StartParsed.Equal(thesisStart) {
		t.Fatalf("viewer event = %+v", m.icsEvent)
	}
	if !strings.HasPrefix(m.icsFilename, "meeting-") || !strings.HasSuffix(m.icsFilename, ".ics") {
		t.Errorf("filename = %q", m.icsFilename)
	}
	if !strings.Contains(m.icsEvent.Description, "Tuesday at 3pm") {
		t.Errorf("description does not quote the message: %q", m.icsEvent.Description)
	}
}

// The UID depends on the message and the start, so reading the same message
// twice gives the same event, which the calendar check then finds.
func TestMeetingICSUIDIsStable(t *testing.T) {
	mt, _ := thesisMeeting(llm.MeetingSource{})
	lm := llmMessage{subject: "Re: thesis", messageID: "<m1@work.example>"}
	_, a, err := meetingICS(mt, lm, "m1")
	if err != nil {
		t.Fatal(err)
	}
	_, b, _ := meetingICS(mt, lm, "other-server-id")
	evA, _ := calendar.ParseICSEventData(a)
	evB, _ := calendar.ParseICSEventData(b)
	if evA.UID == "" || evA.UID != evB.UID {
		t.Errorf("UIDs %q and %q differ", evA.UID, evB.UID)
	}
	mt.Start = mt.Start.Add(24 * time.Hour)
	mt.End = mt.End.Add(24 * time.Hour)
	_, c, _ := meetingICS(mt, lm, "m1")
	if evC, _ := calendar.ParseICSEventData(c); evC.UID == evA.UID {
		t.Error("another start kept the same UID")
	}
}

func TestMeetingKeyNoMeetingIsANotice(t *testing.T) {
	m, _ := meetingModel(t, false, func(llm.MeetingSource) (llm.Meeting, error) { return llm.Meeting{}, llm.ErrNoMeeting })
	m, cmd := meetingKey(t, m, "C")
	res, _ := m.Update(cmd())
	m = res.(*tuiModel)
	if m.icsModalOpen || m.showError || m.showLoad != "" {
		t.Fatalf("modal %v error %v load %q", m.icsModalOpen, m.err, m.showLoad)
	}
	if !strings.Contains(m.notice, "No specific meeting time") {
		t.Errorf("notice = %q", m.notice)
	}
}

func TestMeetingKeyReadOnlySendsNothing(t *testing.T) {
	m, calls := meetingModel(t, true, thesisMeeting)
	m, cmd := meetingKey(t, m, "C")
	if cmd != nil {
		_ = cmd()
	}
	if len(*calls) != 0 {
		t.Fatalf("--read-only called the model %d times", len(*calls))
	}
	if !m.showError || m.err == nil || !strings.Contains(m.err.Error(), "--read-only") {
		t.Errorf("err = %v", m.err)
	}
}

// Esc over the wait drops the answer: a viewer opening later, over whatever
// the user went on to, would take their keys.
func TestMeetingAnswerAfterEscIsDropped(t *testing.T) {
	m, _ := meetingModel(t, false, thesisMeeting)
	m, cmd := meetingKey(t, m, "C")
	m, _ = meetingKey(t, m, "esc")
	if m.showLoad != "" {
		t.Fatalf("Esc left the wait up: %q", m.showLoad)
	}
	res, _ := m.Update(cmd())
	m = res.(*tuiModel)
	if m.icsModalOpen {
		t.Fatal("the viewer opened after Esc")
	}
}

// A mail check landing while the model reads takes the busy notice down;
// the answer must still open the viewer.
func TestMeetingAnswerSurvivesAFetchLanding(t *testing.T) {
	m, _ := meetingModel(t, false, thesisMeeting)
	m, cmd := meetingKey(t, m, "C")
	m.endFetchLoad()
	res, _ := m.Update(cmd())
	m = res.(*tuiModel)
	if !m.icsModalOpen {
		t.Fatalf("the viewer did not open after a fetch landed; err %v", m.err)
	}
}

// The meeting file is written in UTC; the viewer shows the reader's clock,
// which is how the user checks the model's reading.
func TestMeetingViewerShowsLocalTime(t *testing.T) {
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Skip("no tzdata")
	}
	readerZoneOverride.Store(chicago)
	t.Cleanup(func() { readerZoneOverride.Store(nil) })

	m, _ := meetingModel(t, false, thesisMeeting) // 15:00 UTC is 09:00 in Chicago
	m, cmd := meetingKey(t, m, "C")
	res, _ := m.Update(cmd())
	m = res.(*tuiModel)
	view := m.View()
	if !strings.Contains(view, "09:00 - 10:00 CST") {
		t.Errorf("viewer does not show the local time:\n%s", view)
	}
	if !strings.Contains(m.icsFilename, "2026-12-15-0900") {
		t.Errorf("filename %q is not named by the local time", m.icsFilename)
	}
}
