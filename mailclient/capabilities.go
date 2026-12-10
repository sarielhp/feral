package mailclient

import (
	"slices"
	"strings"
)

// Capabilities is what a backend declares about itself beyond its name:
// the facts above the backends used to re-derive by comparing BackendType()
// against "gmail", "jmap", "outlook" or "mbox" at eleven sites. Each field
// is one such fact, named for the property it is, so a caller asks what a
// backend can do or is like instead of which backend it is.
//
// BackendType() itself stays: it is identity, displayed in listings and
// compared by transfer.SameAccount, where two clients of different backends
// are different accounts however alike their capabilities. Behaviour must
// never branch on it again -- declare the fact here instead.
//
// Capabilities() is on BackendInfo (and so on Reader) deliberately. The
// decorators forward it for free -- ReadOnlyMailClient embeds Reader and
// CheckingMailClient embeds MailClient -- so a caller holding the client
// mailops built sees the backend's declaration through both wrappers, and a
// new backend cannot satisfy MailClient without declaring one: leaving the
// method out is a compile error, not a silent zero.
//
// A new backend (IMAP is next, then a Maildir/local-folder one) declares:
//
//   - WellKnownFolders for every system folder whose name it knows without
//     listing the server, or whose ReportSpam destination is fixed by the
//     backend rather than by configuration. Empty means "discover it from
//     the listing", which is the safe default for a conventional server.
//   - AuthoredFolderNames only if it resolves several spellings of its
//     Sent/Drafts folders and can recognise them from the name alone.
//   - SingleFolder if the account holds exactly one folder and cannot move
//     a message to another one (an mbox file). A Maildir backend with real
//     folders is not single-folder.
//   - FoldersHaveRoles if GetLabelItems populates Item.Role from the
//     server, so callers may act on a role. Only then is a role read.
//   - RemoveByDelete if removing a transferred message from this account
//     deletes it (DeleteMessages) rather than moving it to a trash folder:
//     false (the default) is "move the original to trash", true suits a
//     backend whose messages are files.
//   - IDsChangeOnMove if the server replaces message IDs when a message
//     moves, so an ID recorded before a move names nothing after it. This
//     one may be dynamic -- Outlook's depends on which ID scheme the
//     account's cache manifest records -- so compute it from the cache,
//     as outlook's Capabilities does, not from the backend name alone.
//
// The zero value is a conventional multi-folder server: discoverable
// folders, a configured spam folder, trash-based removal and stable IDs.
type Capabilities struct {
	// WellKnownFolders are system-folder names the backend knows a
	// priori. A non-empty name is authoritative: the caller uses it
	// without listing the server. Spam is also authoritative over the
	// configured spam folder when non-empty, because it names where
	// this backend's ReportSpam files a message whatever is configured.
	WellKnownFolders WellKnownFolders

	// AuthoredFolderNames are spellings, matched case-insensitively,
	// that name this backend's Sent or Drafts folder from the name
	// alone -- including spellings a listing or a typed reference may
	// carry instead of the canonical WellKnownFolders names. When it
	// is non-empty it is the whole authored-folder test and no listing
	// is consulted; when empty, authored folders are found by comparing
	// against the resolved Sent and Drafts targets.
	AuthoredFolderNames []string

	// SingleFolder reports whether the account holds exactly one
	// folder: there is nowhere to move a message to inside the
	// account, and no folder to create.
	SingleFolder bool

	// FoldersHaveRoles reports whether GetLabelItems fills Item.Role
	// with the server's role for the folder (JMAP's "snoozed" and
	// friends). Callers must not read roles from a backend that does
	// not declare this -- its listing may be expensive, and any role
	// text in it means nothing.
	FoldersHaveRoles bool

	// RemoveByDelete reports whether removing a message from this
	// account, after a transfer confirmed it elsewhere, deletes the
	// message rather than moving it to this account's trash folder.
	RemoveByDelete bool

	// IDsChangeOnMove reports whether the server replaces a
	// message's ID when the message moves to another folder, so an
	// ID recorded before the move names nothing after it. False is
	// the safe default: recorded IDs stay valid across a move.
	IDsChangeOnMove bool
}

// WellKnownFolders is the set of system folders a backend names without
// being asked. See Capabilities.WellKnownFolders for what non-empty means.
type WellKnownFolders struct {
	Archive string
	Drafts  string
	Sent    string
	Spam    string
}

// IsAuthoredFolderName reports whether name is one of the authored-folder
// spellings the backend declares, under any casing and with surrounding
// space ignored. It is false when the backend declares none.
func (c Capabilities) IsAuthoredFolderName(name string) bool {
	name = strings.TrimSpace(name)
	return slices.ContainsFunc(c.AuthoredFolderNames, func(n string) bool {
		return strings.EqualFold(n, name)
	})
}
