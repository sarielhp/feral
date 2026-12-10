package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/sarielhp/feral/calendar"
)

// calendar's parser strips escapes from the ICS fields it lists as shown
// verbatim (Summary, Description, Location, Organizer, Attendees), but
// Status, RRULE, RDATE and EXDATE reach renderICSEventFields unstripped --
// RRULE even verbatim through formatHumanRRule's unknown-frequency fallback
// -- so a crafted invitation puts its own sequences on the terminal.
func TestIcsFieldEscape(t *testing.T) {
	data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//x//x//EN\r\nBEGIN:VEVENT\r\n" +
		"UID:u1@example.com\r\nDTSTAMP:20260101T000000Z\r\nDTSTART:20260102T100000Z\r\nDTEND:20260102T110000Z\r\n" +
		"SUMMARY:Meet\r\nSTATUS:\x1b[2JCANCELLED\r\nRRULE:FREQ=HOURLY\x1b[5m;COUNT=3\r\n" +
		"RDATE:20260103T100000Z\x1b[2J\r\nEXDATE:20260104T100000Z\x1b]52;c;evil\x07\r\n" +
		"END:VEVENT\r\nEND:VCALENDAR\r\n"
	events, err := calendar.ParseAllICSEventsData([]byte(data))
	if err != nil || len(events) == 0 {
		t.Fatalf("parse: err=%v events=%d", err, len(events))
	}
	plain := lipgloss.NewStyle()
	joined := strings.Join(renderICSEventFields(events[0], plain, plain, lipgloss.Color("")), "\n")
	if strings.Contains(joined, "\x1b") {
		t.Errorf("ICS modal fields carry sender escapes:\n%q", joined)
	}
	if !strings.Contains(joined, "CANCELLED") || !strings.Contains(joined, "HOURLY") {
		t.Errorf("ICS modal fields lost their readable text:\n%q", joined)
	}
}
