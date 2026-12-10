package mailclient

import (
	"errors"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

var errMockDeleteRefused = errors.New("mock: refused")

// FailOnMessage rejects individual IDs inside a batch, and the batch
// methods record only the IDs they accepted (MockMailClient's contract;
// every other batch mutator partitions this way). DeleteMessages must do
// the same: a refused ID is not recorded as deleted, accepted IDs are, and
// the refusal is returned as an error — otherwise a caller reconciling from
// that answer purges a message the server still holds from every index.
func TestMockDeletePartial(t *testing.T) {
	m := &MockMailClient{
		Cfg:           &cfg_g.Config{},
		FailOnMessage: map[email.ID]error{"bad": errMockDeleteRefused},
	}

	err := m.DeleteMessages([]email.ID{"ok1", "bad", "ok2"}, label.FromServer("INBOX"))
	if !errors.Is(err, errMockDeleteRefused) {
		t.Errorf("DeleteMessages error = %v, want the per-message refusal %v", err, errMockDeleteRefused)
	}
	if slices.Contains(m.DeletedMessages, "bad") {
		t.Errorf("DeletedMessages = %v, want only the accepted IDs [ok1 ok2]", m.DeletedMessages)
	}
	for _, id := range []email.ID{"ok1", "ok2"} {
		if !slices.Contains(m.DeletedMessages, id) {
			t.Errorf("DeletedMessages = %v, want it to record accepted %s", m.DeletedMessages, id)
		}
	}
	if len(m.DeletedMessages) != 2 {
		t.Errorf("DeletedMessages = %v, want exactly the two accepted IDs", m.DeletedMessages)
	}
}
