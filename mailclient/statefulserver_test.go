package mailclient

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// Shared helpers for the stateful-server regression tests in this package:
// each server keeps which IDs each folder holds, and each test asserts a
// folder's index against it. One copy, called by every former site.

// fetchFolderIDs lists folder from a stateful server's folders and indexes
// it, as every backend's FetchAndDownloadEmails does.
func fetchFolderIDs(acct cachedir.Account, folders map[string][]email.ID, folder label.Folder) ([]email.ID, error) {
	ids := slices.Clone(folders[serverKey(folder)])
	if err := folderindex.ReplaceAll(acct, folder.String(), ids); err != nil {
		return nil, err
	}
	return ids, nil
}

func putFolderID(folders map[string][]email.ID, folder string, id email.ID) {
	if !slices.Contains(folders[folder], id) {
		folders[folder] = append(folders[folder], id)
	}
}

func takeFolderID(folders map[string][]email.ID, folder string, id email.ID) {
	folders[folder] = slices.DeleteFunc(slices.Clone(folders[folder]), func(x email.ID) bool { return x == id })
}

// assertFolderForgotten checks folder has no index at all: forgotten counts
// as unknown (the next listing rebuilds it), not as an empty listing.
func assertFolderForgotten(t *testing.T, acct cachedir.Account, folder string) {
	t.Helper()
	ids, err := folderindex.IDs(acct, folder)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("folder %s index = %v, %v; want forgotten (no index)", folder, ids, err)
	}
}

// assertFolderIndex checks folder's index holds exactly want, each ID once.
// An absent index counts as empty.
func assertFolderIndex(t *testing.T, acct cachedir.Account, folder string, want ...email.ID) {
	t.Helper()
	got, err := folderindex.IDs(acct, folder)
	if err != nil && len(want) == 0 {
		return
	}
	if err != nil {
		t.Errorf("folder %s index: %v", folder, err)
		return
	}
	seen := map[email.ID]bool{}
	for _, id := range got {
		if seen[id] {
			t.Errorf("folder %s index lists %s twice: %v", folder, id, got)
		}
		seen[id] = true
	}
	for _, id := range want {
		if !seen[id] {
			t.Errorf("folder %s index = %v, want it to hold %s", folder, got, id)
		}
	}
	for _, id := range got {
		if !slices.Contains(want, id) {
			t.Errorf("folder %s index = %v, want only %v", folder, got, want)
		}
	}
}
