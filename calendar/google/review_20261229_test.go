package google

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"

	gcal "google.golang.org/api/calendar/v3"
	"google.golang.org/api/option"
)

type reviewTransport struct {
	master    bool
	writes    []string
	failReads bool
}

func (r *reviewTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	code := 200
	body := `{"items":[]}`
	switch {
	case req.Method != "GET":
		r.writes = append(r.writes, req.Method+" "+req.URL.Path)
		body = `{"id":"written"}`
	case r.master:
		body = `{"items":[{"id":"master","iCalUID":"series@example.org","summary":"Weekly","recurrence":["RRULE:FREQ=WEEKLY"]}]}`
	case r.failReads:
		code = 403
		body = `{"error":{"code":403,"message":"failed lookup"}}`
	case req.URL.Query().Get("iCalUID") == "":
		body = `{"items":[{"id":"other","iCalUID":"other@example.org","summary":"Office hours"}]}`
	}
	return &http.Response{Request: req, StatusCode: code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestReviewDec29CalendarIdentity(t *testing.T) {
	for _, fail := range []bool{false, true} {
		tr := &reviewTransport{failReads: fail}
		srv, err := gcal.NewService(t.Context(), option.WithHTTPClient(&http.Client{Transport: tr}))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
		_, _, err = checkAndAddEvent(srv, &ICSEvent{UID: "new@example.org", Summary: "Office hours", StartParsed: start, EndParsed: start.Add(time.Hour)})
		if len(tr.writes) != 0 || err == nil {
			t.Errorf("failed reads=%v, attempted %v, err=%v", fail, tr.writes, err)
		}
	}
}

func TestReviewDec29SingleOccurrence(t *testing.T) {
	tr := &reviewTransport{master: true}
	srv, err := gcal.NewService(t.Context(), option.WithHTTPClient(&http.Client{Transport: tr}))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	_, _, err = checkAndAddEvent(srv, &ICSEvent{UID: "series@example.org", Summary: "Weekly", RecurrenceID: "20261110T090000Z", StartParsed: start, EndParsed: start.Add(time.Hour)})
	if err == nil || len(tr.writes) != 0 {
		t.Fatalf("single exception tried %v err=%v", tr.writes, err)
	}
}
func TestReviewDec29ExactInboxRevisions(t *testing.T) {
	cfg := &cfg_g.Config{AccountCache: cachedir.At(t.TempDir())}
	cl := &mailclient.MockMailClient{Cfg: cfg, DownloadedIDs: map[string][]email.ID{"InboxBackup": {"unavailable"}}}
	for id, seq := range map[email.ID]string{"old": "3", "new": "4"} {
		raw := "Subject: Invite\r\nContent-Type: text/calendar; name=event.ics\r\nContent-Disposition: attachment; filename=event.ics\r\n\r\nBEGIN:VCALENDAR\r\nVERSION:2.0\r\nBEGIN:VEVENT\r\nUID:event@example.org\r\nSEQUENCE:" + seq + "\r\nSUMMARY:" + string(id) + "\r\nDTSTART:20260902T140000Z\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n"
		if err := msg.Store(cfg.AccountCache, id, []byte(raw), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	for _, ids := range [][]email.ID{{"old", "new"}, {"new", "old"}} {
		cl.DownloadedIDs["Inbox"] = ids
		got, err := inboxEvents(cl)
		if err != nil || len(got) != 1 || got[0].Summary != "new" {
			t.Fatalf("ids %v, events %+v, err %v", ids, got, err)
		}
	}
}

func TestReviewDec29ExactUIDPatch(t *testing.T) {
	tr := &reviewTransport{master: true}
	srv, err := gcal.NewService(t.Context(), option.WithHTTPClient(&http.Client{Transport: tr}))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	_, _, err = checkAndAddEvent(srv, &ICSEvent{UID: "series@example.org", Summary: "Weekly", StartParsed: start, EndParsed: start.Add(time.Hour)})
	if err != nil || len(tr.writes) != 1 || !strings.HasPrefix(tr.writes[0], "PATCH ") || !strings.HasSuffix(tr.writes[0], "/master") {
		t.Fatalf("writes %v err=%v", tr.writes, err)
	}
}
