package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

func TestParseMeetingReply(t *testing.T) {
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Skip("no tzdata")
	}
	newYork, _ := time.LoadLocation("America/New_York")
	berlin, _ := time.LoadLocation("Europe/Berlin")
	// Sunday, Dec 6 2026, evening in Chicago: the day "How about 2:00pm EST
	// Wednesday?" was sent, which three local models each resolved wrongly.
	sent := time.Date(2026, 12, 6, 20, 18, 0, 0, chicago)
	day := func(loc *time.Location, d, h, mi int) time.Time { return time.Date(2026, 12, d, h, mi, 0, 0, loc) }
	tests := []struct {
		name       string
		raw        string
		start, end time.Time
		noMeeting  bool
		wantErr    bool
	}{
		{name: "weekday and zone", raw: `{"found":true,"weekday":"Wednesday","time":"14:00","timezone":"EST","quote":"How about 2:00pm EST Wednesday?"}`,
			start: day(newYork, 9, 14, 0), end: day(newYork, 9, 15, 0)},
		{name: "a computed date that misses the weekday loses to it", raw: `{"found":true,"date":"2026-12-08","weekday":"Wednesday","time":"2:00pm","timezone":"EST","quote":"2:00pm EST Wednesday 8"}`,
			start: day(newYork, 9, 14, 0), end: day(newYork, 9, 15, 0)},
		{name: "a date not in the quote is ignored", raw: `{"found":true,"date":"2026-12-13","weekday":"Wed","time":"14:00","quote":"Wednesday at 2"}`,
			start: day(chicago, 9, 14, 0), end: day(chicago, 9, 15, 0)},
		{name: "a quoted date", raw: `{"found":true,"date":"2026-12-14","weekday":"Monday","time":"15:00","end_time":"17:00","timezone":"central time","quote":"3pm central time on Monday Dec 14"}`,
			start: day(chicago, 14, 15, 0), end: day(chicago, 14, 17, 0)},
		{name: "the same weekday is next week", raw: `{"found":true,"weekday":"Sunday","time":"10am","quote":"Sunday at 10am"}`,
			start: day(chicago, 13, 10, 0), end: day(chicago, 13, 11, 0)},
		{name: "next week's Thursday", raw: `{"found":true,"weekday":"Thursday","next_week":true,"time":"09:30","quote":"next week Thursday 9:30"}`,
			start: day(chicago, 10, 9, 30), end: day(chicago, 10, 10, 30)},
		{name: "tomorrow at noon in Berlin", raw: `{"found":true,"relative":"tomorrow","time":"noon","timezone":"Europe/Berlin","quote":"tomorrow at noon"}`,
			// Sunday 20:18 in Chicago is already Monday in Berlin.
			start: day(berlin, 8, 12, 0), end: day(berlin, 8, 13, 0)},
		{name: "an end before the start is an hour", raw: `{"found":true,"relative":"today","time":"14:00","end_time":"13:00","quote":"today 2pm"}`,
			start: day(chicago, 6, 14, 0), end: day(chicago, 6, 15, 0)},
		{name: "fenced after thinking", raw: "<think>{nope}</think>\n```json\n{\"found\":true,\"weekday\":\"Wednesday\",\"time\":\"14:00\",\"quote\":\"Wednesday at 2pm\"}\n```",
			start: day(chicago, 9, 14, 0), end: day(chicago, 9, 15, 0)},
		{name: "not found", raw: `{"found":false}`, noMeeting: true},
		{name: "no time of day", raw: `{"found":true,"weekday":"Wednesday","time":""}`, noMeeting: true},
		{name: "no day", raw: `{"found":true,"time":"14:00","quote":"at 2pm"}`, noMeeting: true},
		{name: "a time that is no clock reading", raw: `{"found":true,"weekday":"Wednesday","time":"morning","quote":"Wednesday morning"}`, noMeeting: true},
		// qwen2.5:3b on a real message: the date left out, 3pm read as 13:00.
		{name: "an hour the quote does not name", raw: `{"found":true,"date":"","weekday":"Monday","time":"13:00","timezone":"central","quote":"at 3pm central time (4pm Eastern time) on Monday Dec 14"}`, noMeeting: true},
		{name: "a date the model left out is read from its quote", raw: `{"found":true,"date":"","weekday":"Monday","time":"15:00","timezone":"central","quote":"at 3pm central time (4pm Eastern time) on Monday Dec 14"}`,
			start: day(chicago, 14, 15, 0), end: day(chicago, 14, 16, 0)},
		{name: "an ordinal day", raw: `{"found":true,"date":"2026-12-07","weekday":"Monday","time":"12:30","quote":"this coming Monday, December 7^th, w/ the formal meeting starting at 12:30pm"}`,
			start: day(chicago, 7, 12, 30), end: day(chicago, 7, 13, 30)},
		{name: "a meeting already past", raw: `{"found":true,"date":"2026-11-29","weekday":"Sunday","time":"14:00","quote":"Get-together, Sunday Nov 29 at 2pm"}`, noMeeting: true},
		{name: "an empty reply", raw: "", wantErr: true},
		{name: "prose", raw: "There is no meeting here.", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseMeetingReply(tt.raw, sent, chicago)
			switch {
			case tt.noMeeting:
				if !errors.Is(err, ErrNoMeeting) {
					t.Fatalf("err = %v, want ErrNoMeeting", err)
				}
				return
			case tt.wantErr:
				if err == nil || errors.Is(err, ErrNoMeeting) {
					t.Fatalf("err = %v, want a parse error", err)
				}
				return
			case err != nil:
				t.Fatal(err)
			}
			if !got.Start.Equal(tt.start) || !got.End.Equal(tt.end) {
				t.Errorf("got %v..%v, want %v..%v", got.Start, got.End, tt.start, tt.end)
			}
		})
	}
}

func TestParseClock(t *testing.T) {
	tests := map[string][2]int{"14:00": {14, 0}, "2:00pm": {14, 0}, "2 PM": {14, 0}, "12am": {0, 0}, "12:30pm": {12, 30},
		"9:05 a.m.": {9, 5}, "noon": {12, 0}, "23:59": {23, 59}}
	for in, want := range tests {
		h, mi, ok := parseClock(in)
		if !ok || h != want[0] || mi != want[1] {
			t.Errorf("parseClock(%q) = %d:%d %v, want %d:%d", in, h, mi, ok, want[0], want[1])
		}
	}
	for _, bad := range []string{"", "afternoon", "25:00", "14pm", "3:75"} {
		if _, _, ok := parseClock(bad); ok {
			t.Errorf("parseClock(%q) accepted", bad)
		}
	}
}

func TestExtractMeeting_SendsSentDateAndReadsReply(t *testing.T) {
	var prompt chatCompletionRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&prompt); err != nil {
			t.Errorf("decode: %v", err)
		}
		reply := `{"found":true,"title":"Thesis chat","weekday":"Tuesday","time":"15:00","location":"Room 3","quote":"Tuesday at 3"}`
		content, _ := json.Marshal(reply)
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%s}}]}`, content)
	}))
	defer server.Close()

	sent := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)
	got, err := ExtractMeeting(context.Background(), cfg_g.LLMConfig{Endpoint: server.URL}, MeetingSource{
		From: "Ann <ann@example.com>", Subject: "chat?", Sent: sent, Body: "How about Tuesday at 3?", Zone: time.UTC,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(prompt.Messages) != 2 || !strings.Contains(prompt.Messages[1].Content, "Sent: Thursday, 2026-12-10 09:30") {
		t.Errorf("prompt does not carry the sent date with its weekday: %+v", prompt.Messages)
	}
	if prompt.MaxTokens != meetingMaxTokens {
		t.Errorf("max_tokens = %d, want %d", prompt.MaxTokens, meetingMaxTokens)
	}
	want := time.Date(2026, 12, 15, 15, 0, 0, 0, time.UTC)
	if !got.Start.Equal(want) || got.Title != "Thesis chat" || got.Location != "Room 3" || got.Quote != "Tuesday at 3" {
		t.Errorf("got %+v", got)
	}
}

func TestQuoteGivesTime(t *testing.T) {
	body := "Thanks!\n> I just scheduled my prelim to be at 3pm central time\n> on Monday Dec 14, but...\n" +
		"Let's meet next week to continue the discussion.\nLunch at noon on Friday?"
	tests := []struct {
		quote string
		want  bool
	}{
		{"I just scheduled my prelim to be at 3pm central time on Monday Dec 14", true},
		{"lunch at NOON on friday", true},
		{"Let's meet next week to continue the discussion.", false},       // in the message, names no time
		{"Let's meet Thursday at 2pm to continue the discussion.", false}, // names a time, not in the message
		{"", false},
		{"3pm", true},
		{"pm", false}, // a fragment of a word is not a quote
	}
	for _, tt := range tests {
		if got := quoteGivesTime(tt.quote, body); got != tt.want {
			t.Errorf("quoteGivesTime(%q) = %v, want %v", tt.quote, got, tt.want)
		}
	}
}

// A meeting the model cannot cite from the message is no meeting.
func TestExtractMeeting_InventedQuoteIsNoMeeting(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		content, _ := json.Marshal(`{"found":true,"weekday":"Thursday","time":"14:00","quote":"Thursday at 2pm works"}`)
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%s}}]}`, content)
	}))
	defer server.Close()
	_, err := ExtractMeeting(context.Background(), cfg_g.LLMConfig{Endpoint: server.URL}, MeetingSource{
		Subject: "Re: paper", Body: "Let's meet next week. Suggest a couple of days that work for you.", Zone: time.UTC,
	})
	if !errors.Is(err, ErrNoMeeting) {
		t.Fatalf("err = %v, want ErrNoMeeting", err)
	}
}

func TestDateInQuote(t *testing.T) {
	base := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		quote string
		want  string
	}{
		{"Mon., Dec 7, 12:30-2pm", "2026-12-07"},
		{"on 5 January at 10am", "2027-01-05"}, // after New Year: next year
		{"Sept 3rd at noon", "2027-09-03"},     // more than two months before: next year
		{"February 30th at 3pm", ""},
		{"Wednesday at 2pm", ""},
	}
	for _, tt := range tests {
		d, ok := dateInQuote(strings.Fields(normalizeForQuote(tt.quote)), base)
		got := ""
		if ok {
			got = d.Format("2006-01-02")
		}
		if got != tt.want {
			t.Errorf("dateInQuote(%q) = %q, want %q", tt.quote, got, tt.want)
		}
	}
}
