package backendtest

import (
	"testing"

	"github.com/sarielhp/feral/label"
)

// SystemFolders fails unless client answers each role of want with its folder.
func SystemFolders(t *testing.T, client interface {
	SystemFolder(role label.Role) (label.Folder, error)
}, want map[label.Role]string) {
	t.Helper()
	for role, folder := range want {
		if got, err := client.SystemFolder(role); err != nil || got.String() != folder {
			t.Errorf("%s = %q, %v; want %q", role, got, err, folder)
		}
	}
}
