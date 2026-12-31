package calendar

import (
	"testing"
	"time"
)

func TestReviewDec29FloatingClock(t *testing.T) {
	t.Setenv("TZ", "America/Chicago")
	ev, err := ParseFirstICSEvent("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:test@example.org\r\nSUMMARY:Office hours\r\nDTSTART:20260108T090000\r\nDTEND:20260108T100000\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := ev.EndParsed.Sub(ev.StartParsed); got != time.Hour {
		t.Fatalf("09:00 to 10:00 lasts %v from %v to %v", got, ev.StartParsed, ev.EndParsed)
	}
}
func TestReviewDec29FloatingSummerDuration(t *testing.T) {
	t.Setenv("TZ", "America/Chicago")
	ev, err := ParseFirstICSEvent("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:summer@example.org\r\nSUMMARY:Summer\r\nDTSTART:20260708T090000\r\nDURATION:PT40M\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n")
	if err != nil {
		t.Fatal(err)
	}
	if ev.StartParsed.UTC().Hour() != 14 || ev.EndParsed.Sub(ev.StartParsed) != 40*time.Minute {
		t.Fatalf("start %v end %v", ev.StartParsed, ev.EndParsed)
	}
}
