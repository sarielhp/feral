package calendar

import (
	"testing"
	"time"
)

// FuzzParseAllICSEventsData reads an invitation as a sender wrote it: it
// must not panic, and what an event card shows carries no terminal control.
func FuzzParseAllICSEventsData(f *testing.F) {
	f.Add([]byte("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:1@example.com\r\nSUMMARY:Lunch \x1b]0;t\x07\r\n" +
		"DTSTART;TZID=Asia/Jerusalem:20261124T120000\r\nDTEND:20261124T130000Z\r\nLOCATION:Room\xc2\x9b2J\r\n" +
		"ORGANIZER;CN=Ann:mailto:ann@example.com\r\nRRULE:FREQ=WEEKLY;COUNT=3\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"))
	f.Add([]byte("BEGIN:VEVENT\nSUMMARY:x\nEND:VEVENT\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		events, err := ParseAllICSEventsData(data)
		if err != nil {
			return
		}
		for _, ev := range events {
			for name, v := range map[string]string{"summary": ev.Summary, "location": ev.Location, "description": ev.Description} {
				for _, r := range v {
					if r == 0x1b || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
						t.Fatalf("%s %q carries control %U", name, v, r)
					}
				}
			}
		}
	})
}

// FuzzBuildEvent writes an event from text an LLM read out of a message: it
// always parses back as the one event it was built as, carries no organizer,
// attendee or recurrence, and its text holds no control but the
// description's line breaks.
func FuzzBuildEvent(f *testing.F) {
	f.Add("Lunch \x1b]0;t\x07", "Room\xc2\x9b2J", "a\r\nb\nEND:VEVENT\nATTENDEE:mailto:x@example.com")
	f.Add("", "", "")
	f.Add("x\nRRULE:FREQ=DAILY", `;,`, "\"q\"")
	start := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, title, location, description string) {
		data, err := BuildEvent(EventSpec{UID: "u@example.com", Title: title, Start: start, End: start.Add(time.Hour),
			Location: location, Description: description})
		if err != nil {
			t.Fatalf("build: %v", err)
		}
		events, err := ParseAllICSEventsData(data)
		if err != nil || len(events) != 1 {
			t.Fatalf("parse back: %v, %d events\n%s", err, len(events), data)
		}
		ev := events[0]
		if !ev.StartParsed.Equal(start) || ev.Organizer != "" || len(ev.Attendees) != 0 || ev.RRule != "" || ev.UID != "u@example.com" {
			t.Fatalf("event changed shape: %+v\n%s", ev, data)
		}
		wantTitle := cleanEventText(title, false)
		if wantTitle == "" {
			wantTitle = "Meeting"
		}
		if ev.Summary != wantTitle || ev.Location != cleanEventText(location, false) || ev.Description != cleanEventText(description, true) {
			t.Fatalf("text did not survive the round trip: %+v\n%s", ev, data)
		}
		for name, v := range map[string]string{"summary": ev.Summary, "location": ev.Location, "description": ev.Description} {
			for _, r := range v {
				if (r < 0x20 && !(name == "description" && r == '\n')) || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
					t.Fatalf("%s %q carries control %U", name, v, r)
				}
			}
		}
	})
}
