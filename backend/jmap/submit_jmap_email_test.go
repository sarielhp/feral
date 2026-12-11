package jmap

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"
)

// SendMail's submission step is the step that sends: an EmailSubmission/set
// method-level error must be returned, not reported as a sent message. (The
// SendEmail path's submitEmail already does this; submitJMAPEmail does not.)
func TestSubmitJMAPEmail_MethodError(t *testing.T) {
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

	c := jmapClientWithTransport(transport)

	err := c.submitJMAPEmail("m1", "b@example.com", "me@example.com")
	if err == nil {
		t.Fatal("submitJMAPEmail returned nil after EmailSubmission/set answered serverFail")
	} else if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("submitJMAPEmail error = %v, want it to name the serverFail", err)
	}
}
