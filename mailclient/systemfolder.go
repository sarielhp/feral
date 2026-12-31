package mailclient

import (
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/label"
)

// SystemFolders finds an account's system folders.
type SystemFolders interface {
	SystemFolder(role label.Role) (label.Folder, error)
}

// IsSpamFolder reports whether folder, as typed, listed or keyed in the cache,
// is the account's spam folder: the one its server names or the one its
// configuration does.
func IsSpamFolder(client interface {
	SystemFolders
	ConfigProvider
}, folder string) bool {
	if cfg := client.Config(); cfg != nil && cfg.SpamFolder != "" && folderindex.SameFolder(folder, cfg.SpamFolder) {
		return true
	}
	spam, err := client.SystemFolder(label.RoleSpam)
	return err == nil && folderindex.SameFolder(folder, spam.String())
}
