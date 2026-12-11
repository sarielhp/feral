package jmap

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
	"git.sr.ht/~rockorager/go-jmap/mail/emailsubmission"
)

// An Identity/get method-level error is not "no identity found for this
// address": the server never answered, so getIdentityID must report the
// server's failure instead of asserting the address has no identity.
func TestGetIdentityID_MethodError(t *testing.T) {
	sess := newTestMailSession("https://test.local/api")
	sess.RawCapabilities[emailsubmission.URI] = []byte("{}")

	c := &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test", Username: "me@example.com"},
		accID:   "acc-1",
		rep:     report.Or(nil),
		client: &jmap.Client{
			Session:    sess,
			HttpClient: jsonTransportClient(`{"sessionState":"s","methodResponses":[["error",{"type":"serverFail","description":"boom"},"0"]]}`),
		},
	}

	_, err := c.getIdentityID("me@example.com")
	if err == nil {
		t.Fatal("getIdentityID returned nil error after Identity/get answered serverFail")
	}
	if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("getIdentityID error = %v, want the serverFail reported, not %q", err, "no identity found")
	}
}
