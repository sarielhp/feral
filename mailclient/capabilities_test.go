package mailclient

import (
	"reflect"
	"testing"
)

// Capabilities must reach a caller through every decorator mailops builds:
// the read-only client embeds Reader and the caching client embeds
// MailClient, and either swallowing the declaration would make a wrapped
// backend look like a conventional one.
func TestCapabilitiesPassThroughDecorators(t *testing.T) {
	want := Capabilities{
		SingleFolder:        true,
		RemoveByDelete:      true,
		WellKnownFolders:    WellKnownFolders{Spam: "Junk Email"},
		AuthoredFolderNames: []string{"Sent Mail"},
	}
	mock := &MockMailClient{CapabilitiesVal: want}
	clients := map[string]MailClient{
		"backend":           mock,
		"read-only":         NewReadOnlyMailClient(mock, "a"),
		"checking":          NewCheckingMailClient(mock, "a", nil),
		"checking over ro":  NewCheckingMailClient(NewReadOnlyMailClient(mock, "a"), "a", nil),
		"checking over raw": NewCheckingMailClient(NewCheckingMailClient(mock, "a", nil), "a", nil),
	}
	for name, c := range clients {
		if got := c.Capabilities(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Capabilities() = %+v, want %+v", name, got, want)
		}
	}
}

func TestCapabilitiesIsAuthoredFolderName(t *testing.T) {
	caps := Capabilities{AuthoredFolderNames: []string{"Sent", "[Gmail]/Drafts"}}
	for _, name := range []string{"sent", " SENT ", "[gmail]/drafts"} {
		if !caps.IsAuthoredFolderName(name) {
			t.Errorf("IsAuthoredFolderName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"[Gmail]/Trash", "Sent Items", ""} {
		if caps.IsAuthoredFolderName(name) {
			t.Errorf("IsAuthoredFolderName(%q) = true, want false", name)
		}
	}
	if (Capabilities{}).IsAuthoredFolderName("Sent") {
		t.Error("a backend declaring no authored names recognised one")
	}
}
