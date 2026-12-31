package tui

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/calendar"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/filebrowser"
	"github.com/sarielhp/feral/keymap"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/llm"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/tui/render"

	"github.com/charmbracelet/bubbles/viewport"
)

const modeIndex int = 0
const modeDetail = 1
const modeCompose = 2

type pendingOpType int

const (
	pendingSpam    pendingOpType = 1
	pendingArchive pendingOpType = 2
	pendingDelete  pendingOpType = 3
	pendingUnspam  pendingOpType = 4
)

const (
	autoRefreshInterval   = 60 * time.Second
	idleActivityThreshold = 30 * time.Second
	minRefreshInterval    = 30 * time.Second
)

type timeTickMsg struct{}

// bgCheckDoneMsg ends a mail check. foreground marks a load the user asked
// for, which owns the loading indicator; a background poll must not clear one
// that belongs to an operation started since.
type bgCheckDoneMsg struct {
	folder     string
	err        error
	foreground bool
}

type errMsg struct {
	err error
	// id is the message whose single-message action failed, when the
	// failure belongs to one: its row was ghosted pending at the key, so
	// the handler clears the mark and reloads the folder it stayed in.
	id email.ID
}

type foldersLoadedMsg struct {
	folders []label.Item
	err     error
	client  mailclient.MailClient
	gen     uint64
}

type emailsLoadedMsg struct {
	client      mailclient.MailClient
	folder      string
	emails      []email.Email
	classifyIDs []email.ID
	// Update. Assigning them to the model from inside the goroutine raced the
	// key handlers that write the same maps, which can abort the process with a
	// non-recoverable "concurrent map writes" fatal error.
	isRead    map[email.ID]bool
	isReplied map[email.ID]bool
	// mergeFlags says the maps cover only these rows -- the unified inbox,
	// drawn from several accounts -- so they are merged into the session's
	// rather than replacing them, which would leave every other folder's
	// messages unread to the cached loader.
	mergeFlags bool
	// flagGen is the model's flagGen when the load was dispatched: a mark
	// made after it is laid back over the maps the load brings.
	flagGen uint64
}

type detailMsg struct {
	owner    email.ID
	original [32]byte
	// id is the message this load was asked for: a reply that lands
	// after the cursor has moved on names another message and is dropped.
	id          email.ID
	headers     string
	fields      []email.HeaderField
	body        string
	attachments []email.Attachment
	crypto      *email.CryptoStatus
}

type doneMsg struct {
	id email.ID
}

type spamDoneMsg struct {
	id email.ID
	// undo is what moved, when the server accepted the move.
	undo *undoBatch
}

type archiveDoneMsg struct {
	id email.ID
	// undo is what moved, when the server accepted the move.
	undo *undoBatch
}

type deleteDoneMsg struct {
	id email.ID
	// undo is what moved, when the server accepted the move.
	undo *undoBatch
}

type unspamDoneMsg struct {
	id email.ID
}

// markedSpamDoneMsg reports the outcome of moving [SPAM] messages to the spam
// folder. Only the moved ids are dropped from the index; failed maps each id
// that stayed put to the reason.
type markedSpamDoneMsg struct {
	ids    []email.ID
	failed map[email.ID]error
}

// spamClassifiedMsg reports whether a message was learned as spam. On success
// it carries the [SPAM] badge in place; on failure err is set and the optimistic
// badge is rolled back.
type spamClassifiedMsg struct {
	id  email.ID
	err error
}

type classifyDoneMsg struct{}

type clearSpamUndoMsg struct {
	time time.Time
}

type deadlineEntry struct {
	EmailID     email.ID
	Sender      string
	Subject     string
	DateText    string
	Description string
	EmailDate   time.Time
}

func (m *tuiModel) isPending(id email.ID) bool {
	_, ok := m.pendingEmails[id]
	return ok
}

func (m *tuiModel) addPending(id email.ID, op pendingOpType) {
	m.pendingEmails[id] = op
}

func (m *tuiModel) removePending(id email.ID) {
	delete(m.pendingEmails, id)
}

// clearPending drops the pending marks of a finished bulk action: every id
// it attempted, accepted or refused, is no longer in flight.
func (m *tuiModel) clearPending(ids []email.ID) {
	for _, id := range ids {
		m.removePending(id)
	}
}

type tuiModel struct {
	mode                    int
	folders                 []label.Item
	emails                  []email.Email
	rawEmails               []email.Email
	expandedThreads         map[threadKey]bool
	pendingThreadExpansions map[email.ID]map[threadKey]bool
	detachedIDs             map[email.ID]bool
	attachedIDs             map[email.ID]bool
	detachedThreadRoot      map[email.ID]threadKey
	lastSaveDir             string // where the last save dialog of this session saved, offered as a jump
	eIdx                    int
	// openID is the message the reader or the preview shows, set when its
	// load starts. selectedID is the list cursor, which a reload moves when
	// that message leaves the folder; the keys must keep meaning the text on
	// screen. detailID is the message whose body has landed. openGone is
	// openID once a reload no longer lists it.
	openID             email.ID
	openAccount        string
	attachmentOwner    email.ID
	attachmentOriginal [32]byte
	detailID           email.ID
	openGone           email.ID
	tree               []*label.TreeNode
	entries            []label.TreeEntry
	cursor             int
	currentF           string
	treeOpen           bool
	showHelp           bool
	showLoad           string
	loadEscNoted       bool // Esc was pressed over a load that cannot be canceled
	vp                 viewport.Model
	done               bool
	width              int
	height             int
	lpr                string
	selectedID         email.ID
	client             mailclient.MailClient
	pendingEmails      map[email.ID]pendingOpType
	detailH            string
	detailFields       []email.HeaderField // the open message's headers in order; nil when detailH says why it could not be read
	headerLevel        headerLevel
	detail             string
	detailCrypto       *email.CryptoStatus
	selectedRow        render.ColoredString
	detailVpDirty      bool
	theme              *render.ThemeManager
	lastTime           time.Time
	lastCheckTime      time.Time
	lastActivityTime   time.Time
	bgCheckingMail     bool
	// relay is the state of the relay-account check; see tui_relay.go.
	relay          relayState
	folderSearch   string
	inFolderSearch bool
	inSearch       bool
	searchQuery    string
	// rowsBeforeFilter is how many rows the list filter was applied to:
	// the header's "X of Y shown" denominator while a filter is active.
	rowsBeforeFilter     int
	fuzzySearch          bool
	fuzzyGlobal          bool
	savedRawEmails       []email.Email
	savedCurrentF        string
	savedExpandedThreads map[threadKey]bool
	detailSearch         string
	inDetailSearch       bool
	inPipePrompt         bool
	pipeCommand          string
	taggedIDs            map[email.ID]bool
	inTagPrefix          bool
	inTagPatternPrompt   bool
	tagPatternQuery      string
	bulkMovingToFolder   bool
	inRemoteSearch       bool
	remoteSearchQuery    string
	remoteSearchLimit    int  // limit the search view was fetched with
	remoteSearchMore     bool // the search view filled its limit
	// convCancel cancels the conversation build in flight (V), and
	// convGen counts builds so a reply landing after Esc -- which bumps
	// the generation -- is told apart from the build on screen.
	convCancel context.CancelFunc
	convGen    uint64
	// convWarning is a finished conversation's server warning, carried
	// across the async open of its saved set so the loaded view's
	// status line shows it instead of the plain message count.
	convWarning       string
	splitPreview      bool
	indexStart        int
	err               error
	globalFolders     []label.Item
	globalTree        []*label.TreeNode
	showGlobalTree    bool
	folderJustChanged bool
	isRead            map[email.ID]bool
	isReplied         map[email.ID]bool
	flagGen           uint64                // counts the read and replied marks made here
	flagEdits         map[email.ID]flagEdit // marks a load in flight may not have seen
	bk                *Backend
	rep               report.Reporter
	showError         bool
	overlayBase       bool // drawing the screen beneath a dimmed overlay
	showDiag          bool
	diagVp            viewport.Model
	attachments       []email.Attachment
	attachmentDrawer  bool
	attCursor         int
	saveStatus        string
	// exitNotice is printed once the program has exited, for an exit that
	// saved a draft: where the local copy is and whether the upload landed.
	exitNotice string
	// draftSyncs is the server-side draft work of each compose session,
	// keyed by its Message-ID; it outlives the session (tui_compose_draft.go).
	draftSyncs map[string]*draftSync
	// exitPending is set while the program waits for a session's server work
	// before exiting; abandonArmed is the first Ctrl+C of an abandon.
	exitPending bool
	// contactPick is the open contacts picker (F5 on the compose screen).
	contactPick *contactPicker
	// aliasView is the open aliases browser (F6), over any screen.
	aliasView *aliasBrowser
	// The help tree's state: helpSection indexes helpScreens, with -1 the
	// topics menu; helpCursor is the menu's row or, on a screen, the
	// selected line of the hierarchy (a group header or an entry);
	// helpScroll is the first body line shown, helpDirect marks a screen
	// its own screen opened, helpOrigin is the screen help was opened on
	// (the only one whose actions run from help), helpFolded holds the
	// folded groups by screen|group, and helpNotice says why the last
	// Enter could not run what it pointed at.
	helpSection   int
	helpCursor    int
	helpScroll    int
	helpDirect    bool
	helpOrigin    int
	helpOriginSet bool
	helpFolded    map[string]bool
	helpNotice    string
	// helpConfirm is a pending run-from-help confirmation (see
	// tui_help_confirm.go): set between Enter on a message action
	// in help and the `y` that runs it, cleared by any other key.
	helpConfirm *helpConfirmState
	// helpFind is the search typed into whichever help screen is open.
	helpFind helpQuery
	// keyMap is the keys of the list and the message view, from keys.json;
	// nil is the defaults (keys()).
	keyMap *keymap.Keymap
	// listViewName is the list view in use, by name ("classic",
	// "compact", "senders", or a user view from config.json's
	// list_views), remembered in tui_state.json; "" is classic, for a
	// model built without newTuiModel.
	listViewName string
	// viewEditor is the list-view column editor (Ctrl+V), open while set;
	// nil means no editor is open. See tui_view_editor.go.
	viewEditor     *viewEditorState
	abandonArmed   bool
	saveStatusTime time.Time
	// notice is a transient confirmation drawn over the bottom line or
	// the last content row, such as where F2 saved a message; it takes
	// no row of its own, so nothing shifts while it shows.
	notice     string
	noticeTime time.Time
	noticeKind noticeKind
	menuOpen   bool
	menuIndex  int
	menuCursor int
	// spamMenuOpen is the F5 spam dialog in the index view; spamMenuCursor is
	// its selection. spamMenuCopying shows its second page, the inboxes the
	// message can be copied into, in place of the actions.
	spamMenuOpen       bool
	spamMenuCursor     int
	spamMenuCopying    bool
	accountOverlayOpen bool
	accountCursor      int
	// virtualBrowserOpen is the F7 dialog listing the account's saved result
	// sets; virtualCursor is its selection and virtualMailboxes what it lists.
	virtualBrowserOpen bool
	virtualCursor      int
	virtualMailboxes   []virtual.Mailbox
	// recentOpen is the F8 dialog listing the folders opened most recently on
	// this account; recentFolders is what it lists, newest first, without the
	// folder on screen, and recentCursor its selection.
	recentOpen    bool
	recentCursor  int
	recentFolders []string
	// folderPositions is the message each folder had selected when it was
	// left this session, keyed by account cache and folder, so that coming
	// back selects it again.
	folderPositions map[string]email.ID
	// history and forward are the views Back and Forward reopen, oldest
	// first. quitConfirmOpen is the dialog Esc opens with nothing to go back
	// to; sentToastUntil ends "Message sent".
	history         []historyEntry
	forward         []historyEntry
	quitConfirmOpen bool
	sentToastUntil  time.Time
	// virtualBox is the saved set the view was opened from, kept because only
	// it records the folder each of its rows came from, which is the source
	// folder an action on a row must name. It is checked against the folder on
	// screen rather than cleared, because currentF moves in a dozen places.
	virtualBox         *virtual.Mailbox
	cfg                *cfg_g.Config
	showSummary        bool
	summaryContent     string
	summaryEmailID     email.ID
	summaryFrom        string
	summarySubject     string
	summaryDate        string
	summaryVp          viewport.Model
	summaryCache       map[email.ID]string
	attachmentHelpOpen bool
	fileBrowserOpen    bool
	fileBrowser        filebrowser.Model
	pendingSaveAtt     email.Attachment
	// pendingMbox is set between ;x's name prompt and the directory the save
	// dialog chooses: the tagged set waiting to be written.
	pendingMbox *pendingMboxExport
	// inSaveNamePrompt is the name prompt ;v and ;x share, with saveNameKind
	// saying what the name is for.
	inSaveNamePrompt bool
	// inMovePrompt is ;a's "account:folder" prompt, moveQuery its text.
	inMovePrompt bool
	moveQuery    string
	// moveCandidates, moveUnavailable, movePickerLoading and
	// movePickerHighlight are the folder picker's state for the prompt's
	// life only: loaded off the Update goroutine when it opens, cleared
	// when it closes. The highlight is -1 for none, else an index into
	// the filtered candidates. movePickerGen tells a load landing
	// after the prompt closed (or reopened) from the current one.
	moveCandidates      []moveCandidate
	moveUnavailable     []string
	movePickerLoading   bool
	movePickerHighlight int
	movePickerGen       uint64
	// inSnoozePrompt is H's "until when" prompt, snoozeQuery its text and
	// snoozeTarget the message it was opened on.
	inSnoozePrompt bool
	snoozeQuery    string
	snoozeTarget   *snoozeTarget
	// inFollowupPrompt is Q's "remind me if no reply by" prompt,
	// followupQuery its text and followupTarget the sent message it was
	// opened on.
	inFollowupPrompt bool
	followupQuery    string
	followupTarget   *followupTarget
	// threadCancel cancels the thread summary in flight (Ctrl+T), and
	// threadGen counts requests so a reply landing after Esc -- which
	// bumps the generation -- is told apart from the one on screen.
	threadCancel context.CancelFunc
	threadGen    uint64
	// inReplyDraftPrompt is compose's Ctrl+R instruction prompt, its
	// typed text, and the request in flight behind it: the cancel
	// func and generation Esc and a late reply are told apart by.
	inReplyDraftPrompt bool
	replyDraftQuery    string
	replyDraftCancel   context.CancelFunc
	replyDraftGen      uint64
	// inSendLaterPrompt is compose's Ctrl+Y "send when?" prompt, its typed
	// text and the error of the last unreadable time, shown in the prompt
	// itself while it stays open.
	inSendLaterPrompt    bool
	sendLaterQuery       string
	sendLaterErr         string
	saveNameKind         saveNameKind
	saveNameQuery        string
	foldersFetching      bool
	foldersFetchPending  bool
	foldersFetchGen      uint64
	lastSpammedTime      time.Time
	undoSpamBanner       string
	summaryQueue         []email.ID
	summaryInFlight      bool
	currentSummarizingID email.ID
	waitingUserSummaryID email.ID
	meetingWaitID        email.ID
	// originalWait is the fetch a reply or forward is waiting for, by its
	// originalSeq; zero when none is.
	originalWait, originalSeq uint64
	savingMessageToFolder     bool
	savingMessageID           email.ID
	savingMessageSourceFolder string
	savingMessageToDisk       bool
	lastSaveTargetFolder      bool
	saveHelpOpen              bool
	sortOption                SortOption
	sortReverse               bool
	// sortBeforeConversation is the sort a conversation view (V) replaced
	// with date order, put back when conversationFolder is left.
	sortBeforeConversation *sortState
	conversationFolder     string
	sortMenuOpen           bool
	sortMenuReverse        bool // the menu was opened with O: its choice sorts descending
	sortMenuCursor         int
	summaryParsedCache     map[email.ID]llm.ParsedSummary
	showDeadlinesAgenda    bool
	deadlinesVp            viewport.Model
	deadlinesCursor        int
	deadlinesList          []deadlineEntry
	icsModalOpen           bool
	icsFilename            string
	icsData                []byte
	icsEvent               *calendar.ICSEvent
	icsEvents              []*calendar.ICSEvent
	icsEventIdx            int
	icsCheckStatus         icsCheckStatus
	blockModalOpen         bool
	removeConfirm          *removeConfirmation // d or S asking first
	blockSenderName        string
	blockSenderEmail       string
	blockMessageID         email.ID
	unsubDialog            *unsubPrompt // the unsubscribe confirmation (X), open while set
	icsInCalendar          bool
	icsDiscrepancy         string
	icsCheckErr            string
	icsAddStatus           string
	icsVp                  viewport.Model
	attModalOpen           bool
	attPreviewAtt          email.Attachment
	attPreviewVp           viewport.Model
	attPreviewStatus       string
	attPreviewStatusTime   time.Time
	attachmentLineOffset   int
	detailSplitOpen        bool
	rightPaneFocus         bool
	hideRightPane          bool
	rightVp                viewport.Model
	rightVpAttFilename     string
	attachmentListOpen     bool
	attachmentViewerOpen   bool
	attachmentViewerVp     viewport.Model
	attachmentDeleted      map[int]bool
	attachmentKeys         []string
	attachmentListCursor   int
	compose                *composeState
	standaloneCompose      bool
	// mouseOff is set while F9 has handed the mouse back to the terminal.
	mouseOff bool
	// lastFrame is the screen as last drawn, and frameKind what it was -- the
	// index or the reader with nothing over it (frameBase), or which overlay;
	// a click is read against them. See tui_mouse_overlay.go.
	lastFrame string
	frameKind string
	// summaryShown is the summary as last put in its viewport; see
	// setupSummaryViewport.
	summaryShown    string
	diagLastContent string
	composeOpts     ComposeOptions
	lockedFolders   map[string]bool
	// undoStack is the session's undoable actions, the latest last; see
	// tui_undo.go.
	undoStack []undoEntry
	// triageOpen is triage mode (I): the folder's messages one at a time,
	// over the list whose cursor it shares. triageFolder is the folder it
	// opened on, for its header; triagePendingID is the message whose
	// decision is in flight, cleared by its done message. See
	// tui_triage.go.
	triageOpen      bool
	triageFolder    string
	triagePendingID email.ID
	// triageAtEnd is set when triage is asked to move past its last
	// message (or decided its last one away): the header then says
	// the end of triage and how to leave it, instead of the move
	// doing nothing. Moving back clears it.
	triageAtEnd bool
	// triageRestoreID is a message an undo restored into triage's folder,
	// named by its done message and consumed by the reload that follows,
	// which steps triage back onto it.
	triageRestoreID email.ID
	// ruleForm is the make-a-rule-from-this-message form (K), open while set;
	// ruleFolderPicking is its folder tree, over the form, while set. See
	// tui_rule_form.go.
	ruleForm          *ruleFormState
	ruleFolderPicking bool
	// attFinder is the attachment finder (A), open while set; see
	// tui_attachment_finder.go.
	attFinder *attFinderState
	// screener is the new-sender screener view (;n), open while set; see
	// tui_screener.go.
	screener *screenerState
}

func newTuiModel(cl mailclient.MailClient, lp string, bk *Backend) *tuiModel {
	// rep is replaced with the program reporter once the TUI is running.
	m := &tuiModel{
		mode:                modeIndex,
		listViewName:        "classic",
		client:              cl,
		lpr:                 lp,
		theme:               render.NewThemeManager(),
		expandedThreads:     make(map[threadKey]bool),
		detachedIDs:         make(map[email.ID]bool),
		attachedIDs:         make(map[email.ID]bool),
		detachedThreadRoot:  make(map[email.ID]threadKey),
		pendingEmails:       make(map[email.ID]pendingOpType),
		lockedFolders:       make(map[string]bool),
		showGlobalTree:      true,
		movePickerHighlight: -1,
		bk:                  bk,
		helpSection:         -1, // the section menu
		lastTime:            time.Now(),
		lastCheckTime:       time.Now(),
		lastActivityTime:    time.Now(),
	}
	if cl != nil && cl.Config() != nil {
		m.isRead = cache.LoadReadState(cl.Config().AccountCache)
		m.isReplied = cache.LoadRepliedState(cl.Config().AccountCache)
	}
	if m.isRead == nil {
		m.isRead = make(map[email.ID]bool)
	}
	if m.isReplied == nil {
		m.isReplied = make(map[email.ID]bool)
	}
	m.vp = viewport.New(70, 20)
	m.diagVp = viewport.New(70, 20)
	m.summaryVp = viewport.New(70, 20)
	m.icsVp = viewport.New(70, 8)
	m.summaryCache = make(map[email.ID]string)
	m.summaryParsedCache = make(map[email.ID]llm.ParsedSummary)
	m.deadlinesVp = viewport.New(70, 20)
	targetFolder := "INBOX"
	if cl != nil {
		targetFolder = cl.InboxFolder().String()
	}
	if lp != "" {
		targetFolder = lp
	}
	slog.Info("newTuiModel initializing", slog.String("labelPrefix", lp), slog.String("targetFolderDefault", targetFolder))

	var cachedFolders []label.Item
	if cl != nil && cl.Config() != nil {
		dir := cl.Config().AccountCache
		if !dir.IsZero() {
			cachePath := filepath.Join(dir.Path(), "labels_cache.json")
			slog.Info("newTuiModel loading cached folders", slog.String("path", cachePath))
			if data, err := os.ReadFile(cachePath); err == nil {
				if unmarshalErr := json.Unmarshal(data, &cachedFolders); unmarshalErr != nil {
					slog.Error("newTuiModel failed to unmarshal cached folders", slog.Any("error", unmarshalErr))
				} else {
					var names []string
					for _, f := range cachedFolders {
						names = append(names, f.FullName)
					}
					slog.Info("newTuiModel loaded cached folders successfully", slog.Int("count", len(cachedFolders)), slog.Any("folderNames", names))
				}
			} else {
				slog.Warn("newTuiModel failed to read cached folders file", slog.Any("error", err))
			}
		}
	}
	if len(cachedFolders) > 0 {
		m.globalFolders = cachedFolders
		m.globalTree = label.BuildLabelTree(cachedFolders)
		if lp != "" {
			lower := strings.ToLower(lp)
			var filtered []label.Item
			for _, f := range cachedFolders {
				if strings.Contains(strings.ToLower(f.FullName), lower) {
					filtered = append(filtered, f)
				}
			}
			slog.Info("newTuiModel filtered cached folders by prefix", slog.Int("filteredCount", len(filtered)), slog.String("prefix", lp))
			cachedFolders = filtered
		}
	}
	if len(cachedFolders) > 0 {
		m.folders = cachedFolders
		m.tree = label.BuildLabelTree(cachedFolders)
		m.buildEntries()
		resolved := label.ResolveFolder(cachedFolders, targetFolder, "INBOX")
		slog.Info("newTuiModel resolved target folder from cache", slog.String("resolvedFolder", resolved), slog.Bool("found", resolved != ""))
		m.setCurrentFolder(resolved)
	} else {
		slog.Warn("newTuiModel found no cached folders; defaulting directly to INBOX")
		m.setCurrentFolder(targetFolder)
	}
	m.loadCachedEmailsForFolder(m.currentF)
	return m
}
