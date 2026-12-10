package label

import "github.com/sarielhp/feral/email"

// Item is one folder or label as the server reports it: its display name, full
// path, message counts and whether it is a label or a server folder.
type Item struct {
	Name           string
	FullName       string
	MessagesTotal  int64
	MessagesUnread int64
	IsLabel        bool
	// CountsUnknown says the counts are a partial sum (some source was
	// never read), so a listing shows "(…)" rather than the partial
	// number as a total. The totals still carry what was counted.
	CountsUnknown bool

	// IsSystem marks a folder the server provides rather than one the user
	// made -- Gmail's INBOX, SENT and the rest. A listing shows these apart
	// from the user's own hierarchy, which was previously done by each backend
	// printing its own two-section output instead of saying which was which.
	IsSystem bool

	// Role is what the server says the folder is for, where it says: a JMAP
	// mailbox role ("inbox", "junk", "snoozed", ...). Empty where the server
	// names no role, which is every backend but JMAP.
	Role string
}

// TreeNode is one node of a label hierarchy, holding its own counts and its
// children in display order.
type TreeNode struct {
	Name           string
	FullName       string
	MessagesTotal  int64
	MessagesUnread int64
	IsLabel        bool
	// CountsUnknown is Item.CountsUnknown carried into the tree, and
	// set on a parent when any descendant's counts are unknown.
	CountsUnknown bool
	Children      []*TreeNode
	Expanded      bool
}

// TreeEntry is one flattened tree row for rendering: the node, its depth, its
// text and the prefix that draws its place in the hierarchy.
type TreeEntry struct {
	Node   *TreeNode
	Depth  int
	Text   string
	Prefix string
}

// MessageFolderRef pairs a message ID with its associated folder name.
type MessageFolderRef struct {
	MessageID email.ID
	Folder    string
}
