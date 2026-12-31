package cfg_acc

import (
	"strings"
	"testing"
)

// A new JMAP account was given a received_folder that the first command run
// on it refused.
func TestFolderDefaultsPassValidation(t *testing.T) {
	for _, accType := range []string{"gmail", "jmap", "outlook"} {
		if _, received, ok := FolderDefaults(accType); !ok || strings.EqualFold(received, "inbox") {
			t.Errorf("%s: received folder %q, %v; the inbox is refused", accType, received, ok)
		}
	}
}
