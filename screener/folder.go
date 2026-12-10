package screener

import (
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/snooze"
)

// FolderName is the folder screened mail waits in, created on its account
// the first time one is screened there.
const FolderName = "Screener"

// OwnFolderName is where screened mail waits on an account whose server
// runs a Screener folder of its own, with a role of its own (FolderNameFor).
const OwnFolderName = "Screener by feral"

// Client is what resolving the screener folder needs of the account. It is
// the snooze client narrowed to that: creating a folder asks no config and
// moves nothing.
type Client interface {
	mailclient.LabelReader
	mailclient.BackendInfo
	EnsureLabelExists(name label.Folder) error
}

// FolderLister is what choosing the screener folder by name reads.
type FolderLister interface {
	mailclient.LabelReader
	mailclient.BackendInfo
}

// EnsureFolder finds the account's screener folder by its exact name, in
// any case, and creates it when there is none. A folder that merely ends
// in the name -- Projects/Screener -- is someone else's and is not used,
// and so is a Screener folder the server runs itself, with any JMAP role
// (FolderNameFor). The resolution is snooze's, shared: snooze.EnsureFolderFor.
func EnsureFolder(c Client) (label.Folder, error) {
	return snooze.EnsureFolderFor(c, FolderName, OwnFolderName, "")
}

// FolderNameFor is the name of the folder screened mail waits in on c's
// account: FolderName, unless the account's Screener folder is the
// server's own -- it carries any JMAP role, and what the server's feature
// does with mail filed there for another reason is not known -- and then
// OwnFolderName. It reads and creates nothing.
func FolderNameFor(c FolderLister) (string, error) {
	return snooze.FolderNameForRole(c, FolderName, OwnFolderName, "")
}
