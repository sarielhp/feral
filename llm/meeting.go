package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sarielhp/feral/cfg_g"
)

// The meeting prompt asks for a small JSON object rather than a calendar
// file: the model only reads the message, and feral writes the .ics itself
// from fields it checks, so nothing the model says becomes an attendee, an
// alarm or a link.
const (
	meetingSystemPrompt = "You read an email and decide whether it proposes a meeting, call or appointment " +
		"at a specific time of day on a specific day.\n" +
		"If several times are proposed, choose the one the latest message settles on; " +
		"if none is settled, choose the first one proposed.\n" +
		"Do not work out dates yourself. Copy only what the email says about the day: " +
		"a calendar date only if the email names the month and day, " +
		"a weekday only if the email names one, \"today\" or \"tomorrow\" only if the email says so.\n" +
		"Reply with one JSON object and nothing else:\n" +
		"{\"found\": true or false, \"title\": short event title, " +
		"\"date\": \"YYYY-MM-DD\" if the email names the month and day, else \"\", " +
		"\"weekday\": the day of the week the email names, such as \"Wednesday\", else \"\", " +
		"\"relative\": \"today\" or \"tomorrow\" if the email says so, else \"\", " +
		"\"next_week\": true if the email says \"next week\" or \"next\" before the weekday, " +
		"\"time\": start time as \"HH:MM\" in 24-hour form, " +
		"\"end_time\": end time as \"HH:MM\" if stated, else \"\", " +
		"\"timezone\": the time zone the email states, such as \"EST\", \"central\" or \"Europe/Berlin\", else \"\", " +
		"\"location\": place, room or meeting link, or \"\", " +
		"\"quote\": the exact words of the email, copied verbatim, that state the day and time}\n" +
		"If no specific day and time of day is proposed, reply {\"found\": false}."

	// meetingMaxTokens is the reply budget: the object is a few lines, and
	// a thinking model (qwen3) spends hundreds before it -- at 400 it never
	// reached the object.
	meetingMaxTokens = 1500

	// meetingMaxInputChars matches the summary bound: a time is often
	// settled deep in a quoted thread.
	meetingMaxInputChars = DefaultMaxInputChars

	// defaultMeetingLength is the length of a meeting whose end is not
	// stated.
	defaultMeetingLength = time.Hour
)

// errEmptyReply is an empty answer, which is what a thinking model gives
// when its reasoning spends the reply budget (gemma4 and qwen3.5 through
// Ollama, seen live).
var errEmptyReply = errors.New("the LLM returned an empty reply; a thinking model may need `feral config set llm_reasoning_effort none`")

// ErrNoMeeting is the model's answer that the message proposes no specific
// meeting time.
var ErrNoMeeting = errors.New("no specific meeting time is proposed in this message")

// MeetingSource is the message a meeting is read from. Sent anchors relative
// dates; Zone is the zone a time is read in when the message states none.
type MeetingSource struct {
	From    string
	Subject string
	Sent    time.Time
	Body    string
	Zone    *time.Location
}

// Meeting is a meeting the model found: the times are instants, already
// placed in a zone.
type Meeting struct {
	Title    string
	Start    time.Time
	End      time.Time
	Location string
	// Quote is the model's citation of the words that give the time, so the
	// user can check its reading against the message.
	Quote string
}

// meetingReply is what the model reads off the message. It reports the
// day as the email words it -- a date, a weekday, "today" -- and never a
// date it worked out: asked to resolve "Wednesday" sent on a Sunday, the
// 7B, 9B and 14B local models each answered with a different wrong day.
// resolveMeetingDay does that arithmetic.
type meetingReply struct {
	Found    bool   `json:"found"`
	Title    string `json:"title"`
	Date     string `json:"date"`
	Weekday  string `json:"weekday"`
	Relative string `json:"relative"`
	NextWeek bool   `json:"next_week"`
	Time     string `json:"time"`
	EndTime  string `json:"end_time"`
	Timezone string `json:"timezone"`
	Location string `json:"location"`
	Quote    string `json:"quote"`
}

// ExtractMeeting asks the model whether src proposes a meeting at a specific
// time, and returns it. ErrNoMeeting means the model found none; any other
// error is a failed request or a reply that is not a usable time.
func ExtractMeeting(ctx context.Context, cfg cfg_g.LLMConfig, src MeetingSource) (Meeting, error) {
	zone := src.Zone
	if zone == nil {
		zone = time.Local
	}
	raw, err := complete(ctx, cfg, chatPrompt{
		System:    meetingSystemPrompt,
		User:      formatMeetingSource(src, zone),
		MaxTokens: meetingMaxTokens,
	})
	if err != nil {
		return Meeting{}, err
	}
	mt, err := parseMeetingReply(raw, src.Sent, zone)
	if err != nil {
		return Meeting{}, err
	}
	if !quoteGivesTime(mt.Quote, src.Subject+"\n"+src.Body) {
		return Meeting{}, ErrNoMeeting
	}
	return mt, nil
}

// quoteGivesTime holds the model to its citation: the words it says give the
// time must be in the message, and must name one -- a digit, noon or
// midnight. A small model asked about "let's meet next week" invents a
// Thursday afternoon and a quote to go with it (seen live with a 3B model);
// the made-up quote is not in the message, and the real one names no time.
func quoteGivesTime(quote, text string) bool {
	q := normalizeForQuote(quote)
	if q == "" || !strings.Contains(" "+normalizeForQuote(text)+" ", " "+q+" ") {
		return false
	}
	if strings.ContainsAny(q, "0123456789") {
		return true
	}
	words := " " + q + " "
	return strings.Contains(words, " noon ") || strings.Contains(words, " midnight ")
}

// normalizeForQuote lowercases s and keeps only its letters and digits, one
// space between runs, so a quote matches across line wrapping, reply markers
// and punctuation the model tidied.
func normalizeForQuote(s string) string {
	var sb strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && sb.Len() > 0 {
				sb.WriteByte(' ')
			}
			sb.WriteRune(r)
			space = false
			continue
		}
		space = true
	}
	return sb.String()
}

// formatMeetingSource gives the model the sent date with its weekday, since
// "Tuesday" means nothing without one, and the zone the user reads in.
func formatMeetingSource(src MeetingSource, zone *time.Location) string {
	var sb strings.Builder
	if !src.Sent.IsZero() {
		fmt.Fprintf(&sb, "Sent: %s\n", src.Sent.In(zone).Format("Monday, 2006-01-02 15:04 MST"))
	} else {
		sb.WriteString("Sent: unknown\n")
	}
	fmt.Fprintf(&sb, "Reader's time zone: %s\n", zone.String())
	fmt.Fprintf(&sb, "From: %s\nSubject: %s\n\n", src.From, src.Subject)
	sb.WriteString(TruncateForModel(src.Body, meetingMaxInputChars))
	return sb.String()
}

// parseMeetingReply reads the model's object out of its reply -- past a
// thinking trace and a code fence -- and turns it into times: the day
// resolved against sent, the clock read in the stated zone (else zone), the
// end an hour later when absent or not after the start.
func parseMeetingReply(raw string, sent time.Time, zone *time.Location) (Meeting, error) {
	if strings.TrimSpace(raw) == "" {
		return Meeting{}, errEmptyReply
	}
	obj, ok := jsonObjectIn(raw)
	if !ok {
		return Meeting{}, fmt.Errorf("LLM reply holds no JSON object")
	}
	var r meetingReply
	if err := json.Unmarshal([]byte(obj), &r); err != nil {
		return Meeting{}, fmt.Errorf("LLM reply is not the expected JSON: %w", err)
	}
	if !r.Found || strings.TrimSpace(r.Time) == "" {
		return Meeting{}, ErrNoMeeting
	}
	if sent.IsZero() {
		sent = time.Now()
	}
	at := meetingZone(r.Timezone, zone)
	day, err := resolveMeetingDay(r, sent.In(at))
	if err != nil {
		return Meeting{}, err
	}
	// A time that is not a clock reading ("morning") is no specific time; one
	// the quote does not name was made up (a 3B model read "3pm" as 13:00).
	h, mi, ok := parseClock(r.Time)
	if !ok || !quoteHasHour(strings.Fields(normalizeForQuote(r.Quote)), h) {
		return Meeting{}, ErrNoMeeting
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), h, mi, 0, 0, at)
	if day.Before(time.Date(sent.In(at).Year(), sent.In(at).Month(), sent.In(at).Day(), 0, 0, 0, 0, at)) {
		return Meeting{}, ErrNoMeeting // a meeting already past when the message was sent
	}
	end := start.Add(defaultMeetingLength)
	if eh, emi, ok := parseClock(r.EndTime); ok {
		if e := time.Date(day.Year(), day.Month(), day.Day(), eh, emi, 0, 0, at); e.After(start) {
			end = e
		}
	}
	return Meeting{
		Title:    strings.TrimSpace(r.Title),
		Start:    start,
		End:      end,
		Location: strings.TrimSpace(r.Location),
		Quote:    strings.TrimSpace(r.Quote),
	}, nil
}

// jsonObjectIn returns the text from the first '{' to the last '}' after any
// thinking trace: a model wraps its object in prose or a code fence however
// firmly it is told not to.
func jsonObjectIn(raw string) (string, bool) {
	if i := strings.LastIndex(raw, "</think>"); i >= 0 {
		raw = raw[i+len("</think>"):]
	}
	start := strings.Index(raw, "{")
	end := strings.LastIndex(raw, "}")
	if start < 0 || end < start {
		return "", false
	}
	return raw[start : end+1], true
}
