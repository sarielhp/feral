package outlook

import (
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/mailclient"
)

// TestSendEmail_MarksAnOutcomeItCannotKnow: SendEmail is one request --
// POST /me/sendMail with the MIME -- so a 5xx other than 503, a reset, a
// cut-off answer or a page that is not Graph's may follow a send that
// happened, and says so with mailclient.ErrSendOutcomeUnknown: an outbox
// flush then holds the message instead of sending it again. A 4xx, 429
// or 503 is Graph saying it did not act, and is not marked.
func TestSendEmail_MarksAnOutcomeItCannotKnow(t *testing.T) {
	cases := []struct {
		name    string
		fault   backendtest.Fault
		unknown bool
	}{
		{"sendMail answered 500", backendtest.FaultServerError, true},
		{"sendMail answered with a page", backendtest.FaultGarbage, true},
		{"sendMail answered cut off", backendtest.FaultTruncated, true},
		{"sendMail connection reset", backendtest.FaultReset, true},
		{"sendMail answered 503", backendtest.FaultUnavailable, false},
		{"sendMail answered 429", backendtest.FaultThrottle, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ft := &backendtest.FaultTransport{Fault: tc.fault, Match: requestTo("POST /sendMail")}
			c, wire := faultClient(t, ft, 5*time.Second)
			err := c.SendEmail([]byte(fakeMIME))
			if err == nil {
				t.Fatal("SendEmail returned nil after a fault")
			}
			if got := errors.Is(err, mailclient.ErrSendOutcomeUnknown); got != tc.unknown {
				t.Errorf("outcome unknown = %v, want %v (err %v)", got, tc.unknown, err)
			}
			if n := wire.sent["POST /v1.0/me/sendMail"]; n != 1 {
				t.Errorf("/me/sendMail was sent %d times, want exactly once (never sent twice)", n)
			}
			if n := wire.sent["POST /v1.0/me/messages"]; n != 0 {
				t.Errorf("a draft was created (%d) on the sendMail path", n)
			}
		})
	}
}

// TestSendEmail_SendMailCarriesTheThreadHeaders: the request is Graph's
// documented MIME send -- POST /me/sendMail, Content-Type text/plain,
// the base64 MIME -- with In-Reply-To and References intact in the body
// Graph receives, as email/compose.go wrote them. The draft path this
// replaces delivered replies with both headers empty.
func TestSendEmail_SendMailCarriesTheThreadHeaders(t *testing.T) {
	raw := "From: Me <me@example.com>\r\nTo: You <you@example.com>\r\n" +
		"Subject: Re: hi\r\nIn-Reply-To: <abc@example.com>\r\n" +
		"References: <root@example.com> <abc@example.com>\r\n\r\nbody of the reply\r\n"

	var mu sync.Mutex
	var gotPath, gotMethod, gotContentType string
	var gotBody []byte
	ft := &backendtest.FaultTransport{}
	c, wire := faultClient(t, ft, 5*time.Second)
	ft.Next = mockTransport(func(req *http.Request) *http.Response {
		body, _ := io.ReadAll(req.Body)
		mu.Lock()
		gotPath, gotMethod, gotContentType, gotBody = req.URL.Path, req.Method, req.Header.Get("Content-Type"), body
		mu.Unlock()
		return fakeGraph(req)
	})

	if err := c.SendEmail([]byte(raw)); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if gotMethod != http.MethodPost || gotPath != "/v1.0/me/sendMail" {
		t.Errorf("request = %s %s, want POST /v1.0/me/sendMail", gotMethod, gotPath)
	}
	if gotContentType != "text/plain" {
		t.Errorf("Content-Type = %q, want text/plain", gotContentType)
	}
	decoded, err := base64.StdEncoding.DecodeString(string(gotBody))
	if err != nil {
		t.Fatalf("the body Graph receives is not base64 MIME: %v", err)
	}
	if string(decoded) != raw {
		t.Errorf("the MIME Graph receives differs from what was built:\n%s\nwant\n%s", decoded, raw)
	}
	for _, hdr := range []string{"In-Reply-To: <abc@example.com>", "References: <root@example.com> <abc@example.com>"} {
		if !strings.Contains(string(decoded), hdr) {
			t.Errorf("the MIME Graph receives lacks %q", hdr)
		}
	}
	total := 0
	for _, n := range wire.sent {
		total += n
	}
	if total != 1 {
		t.Errorf("%d requests were made, want the single /me/sendMail (wire: %v)", total, wire.sent)
	}
}
