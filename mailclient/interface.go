package mailclient

import (
	"context"
	"errors"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// ErrInteractiveAuthRequired reports that an account needs a sign-in that a
// non-interactive process cannot perform.
var ErrInteractiveAuthRequired = errors.New("account needs re-authentication")

// ErrMessageGone reports that a message a change named no longer exists on
// the server. A backend returns it where the server says so; a caller that
// was only finishing a removal may take it as done.
var ErrMessageGone = errors.New("the message no longer exists on the server")

// ErrSendOutcomeUnknown wraps a send failure after which the server may have
// sent the message all the same: it failed (a 5xx other than 503) or its
// answer was unreadable at the step that sends. Sending it again may deliver
// it twice, so an outbox flush holds such a message for the user instead.
// Failures of the transport itself (a reset, a timeout after connecting) are
// recognised by the caller and need no wrapping.
var ErrSendOutcomeUnknown = errors.New("the server may have sent the message; its answer was lost")

// ServerMayHaveActed reports whether an HTTP status answering a request that
// sends means the server may have acted: a 5xx, except 503, which says it
// did not.
func ServerMayHaveActed(status int) bool { return status >= 500 && status != 503 }

// CopyIndexer is a backend whose copy is a new message with an ID of its
// own -- Outlook's: Graph's /copy answers with the new message. It indexes
// each copy under the destination itself, from that answer, including when
// the batch partly failed. CheckingMailClient, which knows only the
// originals' IDs, does not index them there: it used to, so the destination
// listed the original, and deleting or moving "the copy" from there acted on
// the original until the folder was listed again.
type CopyIndexer interface {
	IndexesCopies()
}

// IndexesCopies reports whether c's copies carry IDs of their own that the
// backend indexes itself, looking through the CheckingMailClient and
// ReadOnlyMailClient decorators: a direct type assertion on the outermost
// client misses a backend nested under either, which is how a checking
// client over a checking client ended up indexing the originals.
func IndexesCopies(c MailClient) bool {
	for c != nil {
		if _, ok := c.(CopyIndexer); ok {
			return true
		}
		switch v := c.(type) {
		case *CheckingMailClient:
			c = v.Delegate
		case *ReadOnlyMailClient:
			c = v.Delegate
		default:
			return false
		}
	}
	return false
}

// Role interfaces — consumers depend on the smallest relevant one.
//
// A folder is a label.Folder wherever one is passed in or handed back, so a
// name reaches a backend only after something resolved it against the server
// (label.FromServer) or checked it as a name to create (label.ForCreate). The
// listings stay strings: they are what resolution matches against.

// LabelReader is the read-only view of an account's folders: the names that
// match a prefix, the folders as listable items, and which folder is the inbox.
type LabelReader interface {
	GetMatchingLabels(prefix string) ([]string, error)
	GetLabelItems() ([]cfg_acc.Item, error)
	InboxFolder() label.Folder
	// SystemFolder is the folder the account uses for role, by what the
	// server says and never by a name nested somewhere: label.ErrNoSystemFolder
	// when there is none. It may ask the server, so it is not for a UI thread.
	SystemFolder(role label.Role) (label.Folder, error)
}

type labelWriter interface {
	RenameLabel(oldName, newName label.Folder) error
	FixLabels() error
	DeleteLabel(name label.Folder) error
	EnsureLabelExists(name label.Folder) error
}

// EmailFetcher brings messages into the local cache: a whole folder's contents,
// or the newest messages across every folder of the account.
type EmailFetcher interface {
	FetchAndDownloadEmails(folder label.Folder, cacheSubdir string) ([]email.ID, error)
	FetchLatestAccountEmails(limit int) ([]cfg_acc.MessageFolderRef, error)
	// LatestInboxIDs returns the IDs of the newest limit messages in the
	// inbox, newest first. It asks the server for IDs alone, in one request,
	// and downloads nothing: it is what the new-mail watcher polls, so it has
	// to be cheap enough to run every minute. FetchLatestAccountEmails, by
	// contrast, resolves each message's folder and caches its body.
	LatestInboxIDs(ctx context.Context, limit int) ([]email.ID, error)
	// InboxMessageBefore reports one message the server received into the
	// inbox before cutoff; ok is false when there is none. Which one is
	// unspecified -- Gmail cannot list oldest first -- so it answers "is
	// anything this old still here", not "how old is the oldest". Received is
	// the server's arrival time, never the sender's Date header. It costs a
	// request or two and downloads no body: the relay check runs it every
	// couple of minutes.
	InboxMessageBefore(ctx context.Context, cutoff time.Time) (msg InboxEntry, ok bool, err error)
}

// InboxEntry is a message in the inbox as InboxMessageBefore reports it.
type InboxEntry struct {
	ID       email.ID
	Received time.Time
	Subject  string
}

// MessageAccessor retrieves messages by ID without the caller knowing which
// folder holds them, whether they are cached, or how to download them.
//
// It is the consumer-facing half of the read-through cache: implementations
// read from the local cache when they can and fetch and store only what is
// missing. Callers no longer need a folder prefix to see a message, nor their
// own download loop -- which is what forced `show` to take a label argument and
// what led each backend to grow a private worker pool.
type MessageAccessor interface {
	// GetRawMessage returns the full RFC 5322 payload for a message ID.
	GetRawMessage(msgID email.ID) ([]byte, error)

	// GetRawMessagesBatch returns payloads for several IDs, in the order given.
	// An entry is nil when that message could not be retrieved, and the error
	// reports how many failed, so a partial result is still usable.
	GetRawMessagesBatch(msgIDs []email.ID) ([][]byte, error)

	// GetMessageSummary returns parsed header metadata for one message.
	GetMessageSummary(msgID email.ID) (*email.Email, error)

	// GetMessageSummariesBatch returns header metadata for several IDs, with
	// the same ordering and partial-result rules as GetRawMessagesBatch.
	GetMessageSummariesBatch(msgIDs []email.ID) ([]*email.Email, error)

	// PrefetchMessages makes sure every ID is cached, downloading only what is
	// missing. Unlike the batch getters it never holds more than one message in
	// memory, so it is what an unbounded set -- a folder sync, or an export of
	// every search match -- should use before reading the messages back one at
	// a time.
	PrefetchMessages(msgIDs []email.ID) error

	// GetRawMessageContext returns the full RFC 5322 payload for a message ID, respecting ctx.
	GetRawMessageContext(ctx context.Context, msgID email.ID) ([]byte, error)

	// GetRawMessagesBatchContext returns payloads for several IDs, respecting ctx.
	GetRawMessagesBatchContext(ctx context.Context, msgIDs []email.ID) ([][]byte, error)

	// GetMessageSummaryContext returns parsed header metadata for one message, respecting ctx.
	GetMessageSummaryContext(ctx context.Context, msgID email.ID) (*email.Email, error)

	// GetMessageSummariesBatchContext returns header metadata for several IDs, respecting ctx.
	GetMessageSummariesBatchContext(ctx context.Context, msgIDs []email.ID) ([]*email.Email, error)

	// PrefetchMessagesContext makes sure every ID is cached, respecting ctx.
	PrefetchMessagesContext(ctx context.Context, msgIDs []email.ID) error
}

// EmailSearcher runs a search on the server, across the account's whole
// history rather than the subset that happens to be cached locally.
//
// The server already maintains a full-text index over years of mail; querying
// it is both faster and more complete than anything that could be built over
// the local cache, which holds only what has been downloaded.
type EmailSearcher interface {
	// SearchEmails returns the IDs of matching messages, newest match first as
	// the backend ranks them. A limit of zero or less means every match, across
	// as many pages as the backend needs.
	SearchEmails(query string, limit int) ([]email.ID, error)
}

// ConversationFinder asks the server for candidates for a conversation
// view: the server's own thread of one message, and recent mail with one
// person. Candidates only: a server thread groups mail its own way (Gmail
// by subject, for one), so the caller still decides membership with the
// header rule over the union of the cache and these refs. Returning a
// message's folder with its ID lets the caller prefetch and cache the
// bodies it does not hold yet. Both methods are reads: they pass through
// the read-only decorator unchanged, and a backend with no server thread
// to ask (mbox, whose cache is the whole file) answers with no candidates
// and no error.
type ConversationFinder interface {
	// ConversationCandidates returns the server thread of id: every
	// message the server groups with it, in any folder, as ID/folder
	// refs. An ID the server no longer holds answers ErrMessageGone.
	ConversationCandidates(ctx context.Context, id email.ID) ([]cfg_acc.MessageFolderRef, error)
	// RecentWith returns, newest first as the backend ranks them, at
	// most limit messages received at or after since: messages from
	// addr, and messages from one of own addressed to addr (To, Cc or
	// Bcc). A limit of zero or less means the backend's own bound. The
	// caller re-checks sender, recipients and date over the returned
	// bodies, so a backend may answer a superset its search language
	// can express.
	RecentWith(ctx context.Context, addr string, own []string, since time.Time, limit int) ([]cfg_acc.MessageFolderRef, error)
}

// EmailWriter is the mutating side of message handling: move, copy, mark read
// or unread, return to the inbox, and upload a new message.
type EmailWriter interface {
	MoveEmail(messageIDs []email.ID, source, dest label.Folder) error
	CopyEmail(messageIDs []email.ID, source, dest label.Folder) error
	MarkAsRead(messageIDs []email.ID) error
	// MarkAsUnread is MarkAsRead's inverse: it clears the seen flag so the
	// message reads as new again on every client. A backend that keeps no
	// server-side read state treats it as a no-op, and the local read cache
	// remains the record.
	MarkAsUnread(messageIDs []email.ID) error
	// SetFlagged sets or clears the star/flag on messages: Gmail's STARRED
	// label, JMAP's $flagged keyword, Outlook's flag status. A backend
	// that has no flags (mbox), or is read-only by construction (IMAP),
	// refuses with an unsupported error. A batch that partly succeeds
	// reports a *PartialMoveError naming the messages it refused, as a
	// move does: everything else got the flag state asked for.
	SetFlagged(messageIDs []email.ID, flagged bool) error
	MoveToInbox(messageIDs []email.ID, source label.Folder) error
	UploadRawEmail(rawBytes []byte, target label.Folder) (email.ID, error)
	// DeleteMessages permanently deletes messages, bypassing the trash. It
	// is for a copy whose content must not survive anywhere -- a draft
	// uploaded in the clear before its session was encrypted -- and is not
	// a way to tidy up: a move to the trash is recoverable, this is not.
	DeleteMessages(messageIDs []email.ID, folder label.Folder) error
}

// SpamManager is the spam folder's mutating surface: report messages as spam,
// move or permanently delete the folder's contents, run the political-spam
// audit or action, and train the filter on what the folder holds.
type SpamManager interface {
	ReportSpam(messageIDs []email.ID, source label.Folder) error
	MoveAllSpam(dest label.Folder) error
	DeleteAllSpam() error
	// ShowPoliticalSpam reports political mail in the spam folder. act decides
	// whether it may also do something about it -- blacklist the sender, send
	// an opt-out, delete what it unsubscribed from. An audit passes false and
	// changes nothing, anywhere.
	ShowPoliticalSpam(act bool) error
	LearnSpam() error
}

// Filter is one server-side mail rule as a listing shows it. The strings are
// already human-readable: what a rule matches and what it does differ enough
// between backends that a structured form would be three shapes, not one.
type Filter struct {
	// ID identifies the rule to the user -- Gmail's filter ID, Outlook's
	// display name, an index for a local rule.
	ID string

	// RemoteID is the raw server identifier used for mutations/deletion
	// (e.g. Gmail filter ID, Outlook Graph rule ID).
	RemoteID string

	// Status is an optional qualifier shown beside the ID. Outlook reports
	// enabled or disabled, local rules report whether they have been exported,
	// and Gmail has no such notion and leaves it empty.
	Status string

	Match  string
	Action string

	// Structured criteria for matching against local rules.
	Sender      string
	Subject     string
	TargetLabel string
}

// FilterListing is a backend's answer to "what rules are in force".
type FilterListing struct {
	// Title heads the listing, naming the backend.
	Title string

	// Note explains something the user needs to know to read the list -- JMAP
	// servers have no server-side filters at all, so what is shown there is the
	// local routing rules instead.
	Note string

	Filters []Filter
}

// RuleReader inspects the rules in force without changing anything.
type RuleReader interface {
	GetFilters() (FilterListing, error)
	RewriteRuleLabelCasing(label string) string
}

// RuleWriter applies rules to mail, or pushes them to the server.
type RuleWriter interface {
	CheckAndApplyRules(messageIDs []email.ID, source label.Folder, cacheSubdir string) ([]email.ID, error)
	ExportRules() error
	DeleteFilter(id string) error
}

// RuleManager is the full server-rule surface, combining inspection with the
// ability to apply rules to mail or push them to the server.
type RuleManager interface {
	RuleReader
	RuleWriter
}

// ConfigProvider gives access to the global config.
type ConfigProvider interface {
	Config() *cfg_g.Config
}

// BackendInfo exposes backend identity and what the backend declares about
// itself. BackendType is identity (display, account comparison); behaviour
// branches on Capabilities, never on the name.
type BackendInfo interface {
	BackendType() string
	Capabilities() Capabilities
}

// Reader is everything that cannot change server state.
//
// The split exists for ReadOnlyMailClient. It embeds Reader, so a read method
// added here passes through for free, while a method added to Mutator fails to
// compile until the decorator decides whether to block or simulate it. That is
// the safe direction: forgetting to forward a read is an inconvenience,
// forgetting to block a write is a wrong answer to --read-only.
type Reader interface {
	Validate() error
	LabelReader
	EmailFetcher
	EmailSearcher
	ConversationFinder
	MessageAccessor
	RuleReader
	ConfigProvider
	BackendInfo
}

// Mutator is everything that can change server state.
type Mutator interface {
	labelWriter
	EmailWriter
	SpamManager
	RuleWriter
	SendEmail(rawBytes []byte) error
}

// MailClient is the full union interface for all backend operations.
// Consumers should prefer the narrower role interfaces above.
type MailClient interface {
	Reader
	Mutator
}
