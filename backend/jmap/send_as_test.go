package jmap

import (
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

// jmapClientWithTransport is a client over a fake transport and a session
// that offers mail submission, signed in as me@example.com.
func jmapClientWithTransport(transport http.RoundTripper) *client {
	sess := newTestMailSession("https://test.local/api")
	sess.RawCapabilities[emailsubmission.URI] = []byte("{}")
	return &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test", Username: "me@example.com"},
		accID:   "acc-1",
		rep:     report.Or(nil),
		client: &jmap.Client{
			Session:    sess,
			HttpClient: &http.Client{Transport: transport},
		},
	}
}

// staticReplyTransport answers every request with respBody, capturing
// request bodies when bodies is set.
func staticReplyTransport(bodies *[]string, respBody string) mockTransport {
	return func(req *http.Request) *http.Response {
		body, _ := io.ReadAll(req.Body)
		if bodies != nil {
			*bodies = append(*bodies, string(body))
		}
		return &http.Response{
			StatusCode: 200,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(respBody)),
			Request:    req,
		}
	}
}

// identityClient is a client whose Identity/get answers listJSON, capturing
// every request body in bodies.
func identityClient(listJSON string, bodies *[]string) *client {
	respBody := `{"sessionState":"s","methodResponses":[["Identity/get",{"accountId":"acc-1","list":` + listJSON + `},"0"]]}`
	return jmapClientWithTransport(staticReplyTransport(bodies, respBody))
}

const identityList = `[{"id":"id-primary","email":"me@example.com"},{"id":"id-alias","email":"alias@example.com"},{"id":"id-wild","email":"*@example.org"}]`

func TestGetIdentityID_PrimaryKeepsMatchAndFirstFallback(t *testing.T) {
	c := identityClient(identityList, nil)
	id, err := c.getIdentityID("me@example.com")
	if err != nil || id != "id-primary" {
		t.Fatalf("primary match = %q, %v; want id-primary", id, err)
	}
	// No identity for the primary address: the first identity, as before.
	c = identityClient(`[{"id":"id-first","email":"someone@example.net"}]`, nil)
	id, err = c.getIdentityID("me@example.com")
	if err != nil || id != "id-first" {
		t.Fatalf("primary fallback = %q, %v; want id-first", id, err)
	}
	// An empty From address is the primary address.
	c = identityClient(identityList, nil)
	id, err = c.getIdentityID("")
	if err != nil || id != "id-primary" {
		t.Fatalf("empty From = %q, %v; want id-primary", id, err)
	}
}

func TestGetIdentityID_SendAsExactAndWildcard(t *testing.T) {
	c := identityClient(identityList, nil)
	id, err := c.getIdentityID("ALIAS@example.com")
	if err != nil || id != "id-alias" {
		t.Fatalf("exact send-as = %q, %v; want id-alias", id, err)
	}
	id, err = c.getIdentityID("anyone@example.org")
	if err != nil || id != "id-wild" {
		t.Fatalf("wildcard send-as = %q, %v; want id-wild", id, err)
	}
}

func TestGetIdentityID_SendAsNoMatchErrorsWithoutFallback(t *testing.T) {
	c := identityClient(identityList, nil)
	_, err := c.getIdentityID("nobody@elsewhere.example")
	if err == nil || !strings.Contains(err.Error(), "nobody@elsewhere.example") {
		t.Fatalf("unlisted send-as err = %v; want an error naming the address, never the first identity", err)
	}
}

func TestSendEmail_SendAsNoIdentityMakesNoSubmission(t *testing.T) {
	c, submitted := sendServer(importCreated, 0)
	raw := []byte("From: Alias <nobody@elsewhere.example>\r\nTo: you@example.com\r\nSubject: x\r\n\r\nbody\r\n")
	err := c.SendEmail(raw)
	if err == nil || !strings.Contains(err.Error(), "nobody@elsewhere.example") {
		t.Fatalf("SendEmail err = %v; want the identity refusal naming the From address", err)
	}
	if *submitted != 0 {
		t.Errorf("submitted %d times after the identity refusal, want 0", *submitted)
	}
}

func TestSubmitEmail_EnvelopeMailFromIsTheMessageFrom(t *testing.T) {
	var bodies []string
	// Drive submitEmail directly, capturing its EmailSubmission/set body.
	respBody := `{"sessionState":"s","methodResponses":[["EmailSubmission/set",{"created":{"sub1":{"id":"sub-1"}}},"0"]]}`
	c := jmapClientWithTransport(staticReplyTransport(&bodies, respBody))
	rcpt := []*emailsubmission.Address{{Email: "you@example.com"}}
	if err := c.submitEmail("m1", "id-alias", rcpt, "alias@example.com"); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(bodies, "\n")
	if !strings.Contains(joined, `"mailFrom":{"email":"alias@example.com"}`) {
		t.Fatalf("submission envelope does not carry the message From as MailFrom:\n%s", joined)
	}
	if strings.Contains(joined, `"mailFrom":{"email":"me@example.com"}`) {
		t.Errorf("MailFrom fell back to the primary address:\n%s", joined)
	}
}

func TestSendAsAddresses_JMAPListsIdentityEmails(t *testing.T) {
	c := identityClient(identityList, nil)
	got, err := c.SendAsAddresses()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"me@example.com", "alias@example.com", "*@example.org"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("SendAsAddresses = %v, want %v (wildcard kept)", got, want)
	}
}
