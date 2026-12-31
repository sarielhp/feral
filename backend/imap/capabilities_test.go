package imap

import (
	"reflect"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// IMAP declares one fact beyond the conventional defaults: its IDs do
// not survive a move, because a UID is scoped to one folder under one
// UIDVALIDITY. Folders are discovered from LIST, whose special-use marks only SystemFolder reads,
// and removal would trash rather than delete -- none of which this
// read-only backend currently acts on, each of which a mutating
// successor would have to revisit.
func TestIMAPCapabilities(t *testing.T) {
	c := NewClient(cfg_acc.AccountConfig{Name: "i", Type: "imap"}, &cfg_g.Config{}, report.Discard())
	want := mailclient.Capabilities{IDsChangeOnMove: true}
	if got := c.Capabilities(); !reflect.DeepEqual(got, want) {
		t.Errorf("Capabilities() = %+v, want %+v", got, want)
	}
	if got := c.BackendType(); got != "imap" {
		t.Errorf("BackendType() = %q, want imap", got)
	}
}
