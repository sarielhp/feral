// Package when reads a point in time as a person types it on the command
// line -- "tomorrow 8am", "+2h", "monday 9am", or an absolute date and time
// like "2026-11-20 08:00" -- in the local time zone. Sending later and
// snoozing both ask "when?", and both read the answer here, so the two
// accept the same forms.
//
// Nothing here reads the clock: every function takes now, so a caller can
// test what a form means at any moment, and so a form is read once, against
// one instant.
package when

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Forms lists the accepted forms, for help text and error messages.
const Forms = `"tomorrow 8am", "+2h", "+30m", "+1d", "today 17:00" or "monday 9am"`

// ErrPast is a time that is not after now.
var ErrPast = errors.New("that time is not in the future")

// ErrUnknownForm is text that is none of the accepted forms.
var ErrUnknownForm = errors.New("unrecognized time")

// absoluteLayouts are the absolute forms, read in now's location.
var absoluteLayouts = []string{
	"2006-01-02 15:04",
	"2006-01-02 15:04:05",
	"2006-01-02t15:04", // the text is lowercased before it is read
	"2006-01-02t15:04:05",
}

var (
	relativeTerm = regexp.MustCompile(`^(\d+)([mhdw])`)
	clockTime    = regexp.MustCompile(`^(\d{1,2})(?::(\d{2}))?\s*(am|pm)?$`)
)

// Parse reads s as a point in time relative to now, in now's location. It
// does not care whether the result is in the past; Future does.
func Parse(s string, now time.Time) (time.Time, error) {
	text := strings.ToLower(strings.Join(strings.Fields(s), " "))
	if text == "" {
		return time.Time{}, unknown(s)
	}
	if rest, ok := strings.CutPrefix(text, "+"); ok {
		return parseRelative(s, rest, now)
	}
	if day, clock, ok := strings.Cut(text, " "); ok && (day == "today" || day == "tomorrow") {
		return parseDayClock(s, day, clock, now)
	}
	if t, ok, err := parseWeekday(s, text, now); ok {
		return t, err
	}
	for _, layout := range absoluteLayouts {
		if t, err := time.Parse(layout, text); err == nil {
			return onClock(t, now.Location()), nil
		}
	}
	return time.Time{}, unknown(s)
}

// Future is Parse, refusing a time that is not after now.
func Future(s string, now time.Time) (time.Time, error) {
	t, err := Parse(s, now)
	if err != nil {
		return time.Time{}, err
	}
	if !t.After(now) {
		return time.Time{}, fmt.Errorf("%q is %s: %w", s, t.Format("2006-01-02 15:04 MST"), ErrPast)
	}
	return t, nil
}

func unknown(s string) error {
	return fmt.Errorf("%w %q: use %s", ErrUnknownForm, s, Forms)
}

// weekdayNames is every weekday a form may name, full or three letters.
var weekdayNames = map[string]time.Weekday{
	"sunday": time.Sunday, "sun": time.Sunday,
	"monday": time.Monday, "mon": time.Monday,
	"tuesday": time.Tuesday, "tue": time.Tuesday, "tues": time.Tuesday,
	"wednesday": time.Wednesday, "wed": time.Wednesday,
	"thursday": time.Thursday, "thu": time.Thursday, "thur": time.Thursday, "thurs": time.Thursday,
	"friday": time.Friday, "fri": time.Friday,
	"saturday": time.Saturday, "sat": time.Saturday,
}

// parseWeekday reads "monday 9am", "mon 09:00", a bare "monday" (that
// weekday at 9am) and their "next " forms. The weekday named is the one
// this week, today included, as parseDayClock reads "today": a time
// already past today is left for Future to refuse. "next" asks for the
// occurrence after today's, never today's own. ok is false when text
// names no weekday, for the caller to fall through to the other forms.
func parseWeekday(orig, text string, now time.Time) (time.Time, bool, error) {
	next := false
	if rest, ok := strings.CutPrefix(text, "next "); ok {
		next, text = true, rest
	}
	day, clock, hasClock := strings.Cut(text, " ")
	weekday, isWeekday := weekdayNames[day]
	if !isWeekday {
		return time.Time{}, false, nil
	}
	hour, minute := 9, 0
	if hasClock {
		h, m, ok := parseClock(clock)
		if !ok {
			return time.Time{}, true, unknown(orig)
		}
		hour, minute = h, m
	}
	days := (int(weekday) - int(now.Weekday()) + 7) % 7
	if next && days == 0 {
		days = 7
	}
	y, mo, d := now.Date()
	return onClock(time.Date(y, mo, d+days, hour, minute, 0, 0, time.UTC), now.Location()), true, nil
}

// parseRelative reads "2h", "30m", "1d", "1w" or a run of them ("1d2h"). Days
// and weeks are calendar days, so "+1d" keeps the clock time across a
// daylight-saving change.
func parseRelative(orig, rest string, now time.Time) (time.Time, error) {
	if rest == "" {
		return time.Time{}, unknown(orig)
	}
	days := 0
	var span time.Duration
	for rest != "" {
		m := relativeTerm.FindStringSubmatch(rest)
		if m == nil {
			return time.Time{}, unknown(orig)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n > 100000 {
			return time.Time{}, unknown(orig)
		}
		switch m[2] {
		case "m":
			span += time.Duration(n) * time.Minute
		case "h":
			span += time.Duration(n) * time.Hour
		case "d":
			days += n
		case "w":
			days += 7 * n
		}
		rest = rest[len(m[0]):]
	}
	if days == 0 {
		return now.Add(span), nil
	}
	y, mo, d := now.Date()
	hour, minute, sec := now.Clock()
	day := onClock(time.Date(y, mo, d+days, hour, minute, sec, now.Nanosecond(), time.UTC), now.Location())
	return day.Add(span), nil
}

// parseDayClock reads "today 17:00" or "tomorrow 8am".
func parseDayClock(orig, day, clock string, now time.Time) (time.Time, error) {
	hour, minute, ok := parseClock(clock)
	if !ok {
		return time.Time{}, unknown(orig)
	}
	offset := 0
	if day == "tomorrow" {
		offset = 1
	}
	y, mo, d := now.Date()
	return onClock(time.Date(y, mo, d+offset, hour, minute, 0, 0, time.UTC), now.Location()), nil
}

// onClock is the moment a clock in loc shows what wall does in UTC. A time the
// clock skips when daylight saving begins is read as if it had not been moved
// yet, so 2:30 becomes 3:30: time.Date may answer 1:30, before what was asked.
func onClock(wall time.Time, loc *time.Location) time.Time {
	y, mo, d := wall.Date()
	t := time.Date(y, mo, d, wall.Hour(), wall.Minute(), wall.Second(), wall.Nanosecond(), loc)
	_, offset := t.Zone()
	if skipped := wall.Sub(t.Add(time.Duration(offset) * time.Second)); skipped > 0 {
		return t.Add(skipped)
	}
	return t
}

// parseClock reads a time of day: "8am", "8:30 pm", "08:00", "20:15". With am
// or pm the hour runs 1 to 12 (12am is midnight, 12pm is noon); without, 0 to
// 23, and a bare hour needs its minutes ("8" alone is refused).
func parseClock(s string) (hour, minute int, ok bool) {
	m := clockTime.FindStringSubmatch(s)
	if m == nil {
		return 0, 0, false
	}
	hour, _ = strconv.Atoi(m[1])
	if m[2] != "" {
		minute, _ = strconv.Atoi(m[2])
	}
	if minute > 59 {
		return 0, 0, false
	}
	switch m[3] {
	case "":
		return hour, minute, m[2] != "" && hour <= 23
	case "pm":
		if hour < 1 || hour > 12 {
			return 0, 0, false
		}
		return hour%12 + 12, minute, true
	default: // am
		if hour < 1 || hour > 12 {
			return 0, 0, false
		}
		return hour % 12, minute, true
	}
}
