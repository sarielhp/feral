package jmap

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/backend/backendtest"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// SetFlagged patches the $flagged keyword, and a server that refuses
// one message of the batch is reported as a PartialMoveError naming
// it, with the accepted messages applied.
func TestSetFlagged_PatchesFlaggedKeyword(t *testing.T) {
	noRetryDelay(t)
	server := newFakeJMAP()
	c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(backendtest.FaultNone))

	if err := c.SetFlagged([]mailemail.ID{"m1"}, true); err != nil {
		t.Fatalf("SetFlagged: %v", err)
	}
	if got := string(server.patches["m1"]["keywords/$flagged"]); got != "true" {
		t.Errorf("patch for m1 = %v, want keywords/$flagged true", server.patches["m1"])
	}
	if err := c.SetFlagged([]mailemail.ID{"m1"}, false); err != nil {
		t.Fatalf("SetFlagged false: %v", err)
	}
	if got := string(server.patches["m1"]["keywords/$flagged"]); got != "false" {
		t.Errorf("patch for m1 = %v, want keywords/$flagged false", server.patches["m1"])
	}
}

func TestSetFlagged_PartialRefusal(t *testing.T) {
	noRetryDelay(t)
	server := newFakeJMAP()
	server.refuseUpdate = map[string]bool{"m2": true}
	c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(backendtest.FaultNone))

	err := c.SetFlagged([]mailemail.ID{"m1", "m2"}, true)
	var partial *mailclient.PartialMoveError
	if !errors.As(err, &partial) {
		t.Fatalf("err = %v (%T), want a PartialMoveError", err, err)
	}
	if len(partial.Failed) != 1 || partial.Failed[0] != "m2" {
		t.Errorf("Failed = %v, want [m2]", partial.Failed)
	}
	if !strings.Contains(err.Error(), "not flagged") {
		t.Errorf("err = %q, want it to say not flagged", err)
	}
	if !server.appliedTo([]mailemail.ID{"m1"}, false) {
		t.Error("m1 was not applied although the server accepted it")
	}
	// The raw patch values decode as the keyword states asked for.
	var value bool
	if err := json.Unmarshal(server.patches["m1"]["keywords/$flagged"], &value); err != nil || !value {
		t.Errorf("m1 patch value = %v (%v), want true", value, err)
	}
}
