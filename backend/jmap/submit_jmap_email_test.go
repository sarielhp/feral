package jmap

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"
)

// SendMail's submission step is the step that sends: an EmailSubmission/set
// method-level error must be returned, not reported as a sent message. (The
// SendEmail path's submitEmail already does this; submitJMAPEmail does not.)
func TestSubmitJMAPEmail_MethodError(t *testing.T) {
	sess := newTestMailSession("https://test.local/api")
	sess.RawCapabilities[emailsubmission.URI] = []byte("{}")

	transport := mockTransport(func(req *http.Request) *http.Response {
		body, _ := io.ReadAll(req.Body)
		var respBody string
		if bytes.Contains(body, []byte("Identity/get")) {
			respBody = `{"sessionState":"s","methodResponses":[["Identity/get",{"accountId":"acc-1","list":[{"id":"ident-1","email":"me@example.com"}]},"0"]]}`
		} else {
			respBody = `{"sessionState":"s","methodResponses":[["error",{"type":"serverFail","description":"boom"},"0"]]}`
		}
		return &http.Response{
			StatusCode: 200,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(respBody)),
			Request:    req,
		}
	})

	c := &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test", Username: "me@example.com"},
		accID:   "acc-1",
		rep:     report.Or(nil),
		client: &jmap.Client{
			Session:    sess,
			HttpClient: &http.Client{Transport: transport},
		},
	}

	err := c.submitJMAPEmail("m1", "b@example.com")
	if err == nil {
		t.Fatal("submitJMAPEmail returned nil after EmailSubmission/set answered serverFail")
	} else if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("submitJMAPEmail error = %v, want it to name the serverFail", err)
	}
}
