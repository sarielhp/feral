package llm

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// resolveMeetingDay turns the day the model read off the message into a
// date, counting from sent (already in the meeting's zone). In order: the
// model's calendar date, when its quote holds that day of the month and any
// weekday it names agrees -- otherwise it worked the date out rather than
// copied it; a month and day read from the quote itself, which a small model
// cites while leaving the date out ("on Monday Dec 14"); "today" or
// "tomorrow"; a weekday -- the first one after the sent day, or the one in
// the following week when the message says "next".
func resolveMeetingDay(r meetingReply, sent time.Time) (time.Time, error) {
	base := time.Date(sent.Year(), sent.Month(), sent.Day(), 0, 0, 0, 0, sent.Location())
	quote := strings.Fields(normalizeForQuote(r.Quote))
	weekday, hasWeekday := parseWeekday(r.Weekday)
	if d, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(r.Date), sent.Location()); err == nil {
		if quoteHasDay(quote, d.Day()) && (!hasWeekday || d.Weekday() == weekday) {
			return d, nil
		}
	}
	if d, ok := dateInQuote(quote, base); ok {
		return d, nil
	}
	switch strings.ToLower(strings.TrimSpace(r.Relative)) {
	case "today":
		return base, nil
	case "tomorrow":
		return base.AddDate(0, 0, 1), nil
	}
	if !hasWeekday {
		return time.Time{}, ErrNoMeeting
	}
	ahead := (int(weekday) - int(base.Weekday()) + 7) % 7
	if ahead == 0 {
		ahead = 7
	}
	if r.NextWeek {
		// The weekday of the week after the sent one, weeks starting Monday.
		toMonday := (8 - int(base.Weekday())) % 7
		if toMonday == 0 {
			toMonday = 7
		}
		ahead = toMonday + (int(weekday)+6)%7
	}
	return base.AddDate(0, 0, ahead), nil
}

// leadingNumber is the number a normalized token starts with and what
// follows it: "7th" is 7 and "th", "30pm" 30 and "pm".
func leadingNumber(tok string) (int, string, bool) {
	i := 0
	for i < len(tok) && tok[i] >= '0' && tok[i] <= '9' {
		i++
	}
	if i == 0 || i > 4 {
		return 0, "", false
	}
	n, err := strconv.Atoi(tok[:i])
	return n, tok[i:], err == nil
}

// dayToken reads a day of the month: "14", "7th", "1st"; "7^th", normalized
// to "7 th", arrives as "7".
func dayToken(tok string) (int, bool) {
	n, rest, ok := leadingNumber(tok)
	if !ok || n < 1 || n > 31 {
		return 0, false
	}
	switch rest {
	case "", "st", "nd", "rd", "th":
		return n, true
	}
	return 0, false
}

func quoteHasDay(quote []string, day int) bool {
	for _, tok := range quote {
		if d, ok := dayToken(tok); ok && d == day {
			return true
		}
	}
	return false
}

// monthToken reads a month name or its abbreviation ("dec", "december").
func monthToken(tok string) (time.Month, bool) {
	if len(tok) < 3 {
		return 0, false
	}
	for mo := time.January; mo <= time.December; mo++ {
		name := strings.ToLower(mo.String())
		if strings.HasPrefix(name, tok) && (len(tok) == 3 || tok == name || (tok == "sept" && mo == time.September)) {
			return mo, true
		}
	}
	return 0, false
}

// dateInQuote is the first month and day the quote names, either order
// ("Dec 14", "14 December", "Mon., Dec 7"), in the year that puts it no
// more than two months before the sent day.
func dateInQuote(quote []string, base time.Time) (time.Time, bool) {
	for i := 0; i+1 < len(quote); i++ {
		mo, okM := monthToken(quote[i])
		day, okD := dayToken(quote[i+1])
		if !okM || !okD {
			day, okD = dayToken(quote[i])
			mo, okM = monthToken(quote[i+1])
		}
		if !okM || !okD {
			continue
		}
		d := time.Date(base.Year(), mo, day, 0, 0, 0, 0, base.Location())
		if d.Day() != day {
			continue // February 30th
		}
		if d.Before(base.AddDate(0, -2, 0)) {
			d = d.AddDate(1, 0, 0)
		}
		return d, true
	}
	return time.Time{}, false
}

// Keep clock punctuation until the minute and meridiem agree with the
// model. A date or a room number cannot override an explicit clock.
var quotedClock = regexp.MustCompile(`(?i)\b(?:noon|midnight|[0-9]{1,2}(?::[0-9]{2}(?:\s*[ap]\.?m)?|\s*[ap]\.?m))\b`)

func quoteHasClock(quote string, h, mi int) bool {
	clocks := quotedClock.FindAllString(quote, -1)
	for _, clock := range clocks {
		if strings.EqualFold(clock, "midnight") {
			clock = "00:00"
		}
		hour, minute, ok := parseClock(clock)
		if ok && minute == mi && hour == h {
			return true
		}
	}
	if len(clocks) != 0 || mi != 0 {
		return false
	}
	// "Wednesday at 2" leaves AM/PM implicit.
	words := strings.Fields(normalizeForQuote(quote))
	for i, tok := range words {
		n, rest, ok := leadingNumber(tok)
		if ok && rest == "" && i > 0 && words[i-1] == "at" && (n == h || n == h-12) {
			return true
		}
	}
	return false
}

func parseWeekday(s string) (time.Weekday, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 {
		return 0, false
	}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if strings.HasPrefix(strings.ToLower(d.String()), s[:3]) {
			return d, true
		}
	}
	return 0, false
}

// parseClock reads "14:00", "2:00pm", "2 PM", "2pm" or "noon".
func parseClock(s string) (int, int, bool) {
	s = strings.ToLower(strings.Join(strings.Fields(s), ""))
	s = strings.ReplaceAll(s, ".", "")
	if s == "noon" {
		return 12, 0, true
	}
	pm, am := strings.HasSuffix(s, "pm"), strings.HasSuffix(s, "am")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "pm"), "am")
	hs, ms, found := strings.Cut(s, ":")
	h, err := strconv.Atoi(hs)
	if err != nil {
		return 0, 0, false
	}
	mi := 0
	if found {
		if mi, err = strconv.Atoi(ms); err != nil {
			return 0, 0, false
		}
	}
	if (pm || am) && (h < 1 || h > 12) {
		return 0, 0, false
	}
	switch {
	case pm && h < 12:
		h += 12
	case am && h == 12:
		h = 0
	}
	if h < 0 || h > 23 || mi < 0 || mi > 59 {
		return 0, 0, false
	}
	return h, mi, true
}

// meetingZoneWords are the words an email names a zone by, per zone; the
// standard and daylight abbreviations both mean the region's local time,
// which is how people use them.
var meetingZoneWords = []struct {
	zone  string
	words []string
}{
	{"America/New_York", []string{"est", "edt", "et", "eastern"}},
	{"America/Chicago", []string{"cst", "cdt", "ct", "central"}},
	{"America/Denver", []string{"mst", "mdt", "mt", "mountain"}},
	{"America/Los_Angeles", []string{"pst", "pdt", "pt", "pacific"}},
	{"UTC", []string{"utc", "gmt"}},
}

// zoneForWord is the IANA zone a word names, or "".
func zoneForWord(word string) string {
	for _, z := range meetingZoneWords {
		for _, w := range z.words {
			if w == word {
				return z.zone
			}
		}
	}
	return ""
}

// meetingZone is the zone an email names, else fallback: an abbreviation or
// region word from meetingZoneWords ("central time" too), or an IANA name.
func meetingZone(name string, fallback *time.Location) *time.Location {
	n := strings.ToLower(strings.TrimSpace(name))
	n = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(n, " time"), " standard"))
	if n == "" {
		return fallback
	}
	if iana := zoneForWord(n); iana != "" {
		if loc, err := time.LoadLocation(iana); err == nil {
			return loc
		}
	}
	if loc, err := time.LoadLocation(strings.TrimSpace(name)); err == nil && name != "Local" {
		return loc
	}
	return fallback
}
