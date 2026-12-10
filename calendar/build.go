package calendar

import (
	"bytes"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"
)

// EventSpec is one event to write as an .ics file: what feral itself decided
// to put in it, never a calendar handed over whole by someone else.
type EventSpec struct {
	UID         string
	Title       string
	Start       time.Time
	End         time.Time
	Location    string
	Description string
	// Stamp is DTSTAMP, when the file was made; zero means now.
	Stamp time.Time
}

// maxEventText bounds each text property, so a runaway value cannot become
// a calendar entry pages long.
const maxEventText = 4000

// BuildEvent writes spec as a one-event calendar. Its fields come from text
// a sender controls -- an LLM's reading of a message -- so it carries only a
// title, the times, a location and a description: no attendee, organizer,
// URL, alarm or recurrence, nothing that would make adding it to a calendar
// mail someone or ring later. Text has its control characters removed (the
// description keeps line breaks), and the times are written in UTC, so the
// file needs no VTIMEZONE and means one instant everywhere.
func BuildEvent(spec EventSpec) ([]byte, error) {
	if spec.Start.IsZero() {
		return nil, fmt.Errorf("event has no start time")
	}
	if !spec.End.After(spec.Start) {
		return nil, fmt.Errorf("event ends at or before it starts")
	}
	uid := cleanEventText(spec.UID, false)
	if uid == "" {
		return nil, fmt.Errorf("event has no UID")
	}
	stamp := spec.Stamp
	if stamp.IsZero() {
		stamp = time.Now()
	}
	title := cleanEventText(spec.Title, false)
	if title == "" {
		title = "Meeting"
	}

	ev := ical.NewEvent()
	ev.Props.SetText(ical.PropUID, uid)
	ev.Props.SetDateTime(ical.PropDateTimeStamp, stamp.UTC())
	ev.Props.SetDateTime(ical.PropDateTimeStart, spec.Start.UTC())
	ev.Props.SetDateTime(ical.PropDateTimeEnd, spec.End.UTC())
	ev.Props.SetText(ical.PropSummary, title)
	if loc := cleanEventText(spec.Location, false); loc != "" {
		ev.Props.SetText(ical.PropLocation, loc)
	}
	if desc := cleanEventText(spec.Description, true); desc != "" {
		ev.Props.SetText(ical.PropDescription, desc)
	}

	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, "-//feral//meeting//EN")
	cal.Children = append(cal.Children, ev.Component)

	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, fmt.Errorf("encode event: %w", err)
	}
	return buf.Bytes(), nil
}

// cleanEventText drops every C0 and C1 control and DEL (keeping newlines
// when asked, with CR folded into them), trims the result and caps it.
func cleanEventText(s string, keepNewlines bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var sb strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r':
			if keepNewlines {
				sb.WriteByte('\n')
			} else {
				sb.WriteByte(' ')
			}
		case r == '\t':
			sb.WriteByte(' ')
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == '�':
			continue
		default:
			sb.WriteRune(r)
		}
	}
	out := strings.TrimSpace(sb.String())
	if !keepNewlines {
		out = strings.Join(strings.Fields(out), " ")
	}
	if len(out) > maxEventText {
		cut := maxEventText
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		out = out[:cut]
	}
	return out
}
