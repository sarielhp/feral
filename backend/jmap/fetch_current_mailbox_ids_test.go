package jmap

import (
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// fetchCurrentMailboxIDs feeds CheckAndApplyRules, which already returns the
// matched IDs as remaining plus the error when this fetch fails at transport
// level. An Email/get method-level error must do the same instead of handing
// back an empty map and nil, after which rule moves are applied blind.
func TestFetchCurrentMailboxIDs_MethodError(t *testing.T) {
	c := &client{
		config:  &cfg_g.Config{},
		account: cfg_acc.AccountConfig{Name: "test"},
		accID:   "acc-1",
		rep:     report.Or(nil),
		client: &jmap.Client{
			Session:    newTestMailSession("https://test.local/api"),
			HttpClient: jsonTransportClient(`{"sessionState":"s","methodResponses":[["error",{"type":"serverFail","description":"boom"},"0"]]}`),
		},
	}

	if _, err := c.fetchCurrentMailboxIDs([]jmap.ID{"m1"}); err == nil {
		t.Fatal("fetchCurrentMailboxIDs returned an empty map and nil error after Email/get answered serverFail")
	} else if !strings.Contains(err.Error(), "serverFail") {
		t.Fatalf("fetchCurrentMailboxIDs error = %v, want it to name the serverFail", err)
	}
}
