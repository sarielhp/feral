package calendar

import (
	"strings"
	"testing"
	"time"
)

func TestBuildEvent_RoundTrip(t *testing.T) {
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Skip("no tzdata")
	}
	start := time.Date(2026, 12, 10, 14, 0, 0, 0, chicago)
	data, err := BuildEvent(EventSpec{
		UID: "abc@feral.example", Title: "Budget, review; Q4", Start: start, End: start.Add(90 * time.Minute),
		Location: "Room 2\x1b[31m", Description: "line one\r\nline two \"quoted\"",
		Stamp: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, banned := range []string{"ATTENDEE", "ORGANIZER", "VALARM", "RRULE", "URL", "VTIMEZONE", "\x1b"} {
		if strings.Contains(text, banned) {
			t.Errorf("built ICS contains %q:\n%s", banned, text)
		}
	}
	events, err := ParseAllICSEventsData(data)
	if err != nil || len(events) != 1 {
		t.Fatalf("parse back: %v, %d events", err, len(events))
	}
	ev := events[0]
	if !ev.StartParsed.Equal(start) || !ev.EndParsed.Equal(start.Add(90*time.Minute)) {
		t.Errorf("times = %v..%v, want %v..+90m", ev.StartParsed, ev.EndParsed, start)
	}
	if ev.Summary != "Budget, review; Q4" || ev.UID != "abc@feral.example" {
		t.Errorf("summary %q uid %q", ev.Summary, ev.UID)
	}
	if ev.Location != "Room 2[31m" {
		t.Errorf("location = %q, want the escape removed", ev.Location)
	}
	if ev.Description != "line one\nline two \"quoted\"" {
		t.Errorf("description = %q", ev.Description)
	}
}

func TestBuildEvent_Refuses(t *testing.T) {
	start := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	cases := map[string]EventSpec{
		"no start":    {UID: "u", End: start},
		"end first":   {UID: "u", Start: start, End: start.Add(-time.Hour)},
		"zero length": {UID: "u", Start: start, End: start},
		"no uid":      {UID: "\x01", Start: start, End: start.Add(time.Hour)},
	}
	for name, spec := range cases {
		if _, err := BuildEvent(spec); err == nil {
			t.Errorf("%s: built without error", name)
		}
	}
}

func TestBuildEvent_UntitledIsMeeting(t *testing.T) {
	start := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	data, err := BuildEvent(EventSpec{UID: "u", Start: start, End: start.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := ParseICSEventData(data)
	if err != nil || ev.Summary != "Meeting" {
		t.Fatalf("summary = %v, %v", ev, err)
	}
}

// A sender's TEXT is unescaped, not split: go-ical's Text keeps only what
// comes before an unescaped comma, and the one-line fields fold breaks.
func TestParseICSText_UnescapesWithoutSplitting(t *testing.T) {
	data := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//x//EN\r\nBEGIN:VEVENT\r\nUID:1@example.com\r\n" +
		"DTSTART:20261210T140000Z\r\nDTEND:20261210T150000Z\r\n" +
		"SUMMARY:Lunch, then coffee\\nafter\r\nLOCATION:Room 2\\, east wing\\; floor 3\r\n" +
		"DESCRIPTION:a, b\\nc \\\\ d \\q\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
	ev, err := ParseICSEventData([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Summary != "Lunch, then coffee after" {
		t.Errorf("summary = %q", ev.Summary)
	}
	if ev.Location != "Room 2, east wing; floor 3" {
		t.Errorf("location = %q", ev.Location)
	}
	if ev.Description != "a, b\nc \\ d \\q" {
		t.Errorf("description = %q", ev.Description)
	}
}
