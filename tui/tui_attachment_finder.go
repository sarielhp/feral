package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"

	tea "github.com/charmbracelet/bubbletea"
)

// The attachment finder (A on the list): every attachment of the open
// folder's cached messages in one sortable list, with a toggle to the whole
// account. Uncached messages are counted, not fetched silently: f prefetches
// them, then the finder rescans. Enter opens the selected attachment the way
// the attachment modal does (writeTempAttachment + openAttachmentFile, so
// HTML goes through email.ForBrowser); s saves it through the existing save
// dialog.

const (
	// loadAttFinderScan is the busy notice of the finder's local scan.
	loadAttFinderScan = "Scanning cached messages for attachments... (Esc to cancel)"
	// loadAttFinderFetch is the busy notice of the prefetch key (f). It is
	// "Downloading..."'s sibling, not "Downloading..." itself: that one is
	// what busyFetching treats as a fetch the user may leave for the folder
	// tree, and this one cancels through the finder's context instead.
	loadAttFinderFetch = "Downloading missing messages... (Esc to cancel)"
)

// attFinderLimit bounds one scan. The header says when it stopped. It is a
// variable so a test can lower it without scanning 5000 attachments.
var attFinderLimit = 5000

// attFinderNote is the header line of a scan that stopped at the limit.
func attFinderNote() string {
	return fmt.Sprintf("stopped at %d attachments", attFinderLimit)
}

// attSortKey is one column of the finder, cycled with one key (o).
type attSortKey int

const (
	attSortName attSortKey = iota
	attSortType
	attSortSize
	attSortSender
	attSortDate
)

func (k attSortKey) String() string {
	switch k {
	case attSortType:
		return "type"
	case attSortSize:
		return "size"
	case attSortSender:
		return "sender"
	case attSortDate:
		return "date"
	default:
		return "name"
	}
}

// attFinderEntry is one row: one attachment of one cached message, with the
// message's sender and date beside it. The attachment's bytes are not held:
// the size is all the listing shows, and open/save re-read the one message
// (see attFinderAttachment) once, so a scan of 5000 attachments stays small.
type attFinderEntry struct {
	msgID    email.ID
	account  string // issuing account's cache, for account scope and prefetch
	name     string
	typ      string
	size     int
	sender   string
	date     time.Time
	fileDate string // the message's date text, for the date column
}

// attFinderScan is what one scan of a scope found.
type attFinderScan struct {
	entries   []attFinderEntry
	uncached  int
	truncated bool // the scan stopped at attFinderLimit
}

// attFinderScope identifies one scan target: the open folder of the active
// account, the whole cache of one account, or the unified inbox.
type attFinderScope struct {
	account string
	cache   cachedir.Account
	folder  string
	whole   bool
	unified bool
	rows    []email.Email
	name    string
}

// attFinderState is the finder's screen state, held in one pointer so no
// flag outlives it: nil means no finder is open.
type attFinderState struct {
	open        bool
	whole       bool // the whole account, once the toggle is pressed
	unified     bool
	account     string
	cache       cachedir.Account
	folder      string
	name        string
	entries     []attFinderEntry
	uncached    int
	truncated   bool
	filter      string
	typing      bool
	sort        attSortKey
	desc        bool
	cursor      int
	cancel      context.CancelFunc
	gen         uint64
	rows        []email.Email
	caches      map[string]cachedir.Account // unified scope: each entry's account cache
	uncachedIDs []email.ID                  // the scope's messages with no cached body, for f
	scanNeeded  bool
}

// visible is the entries the filter keeps, in the sort in effect. The order
// within an equal key is the entries' own, so a tie never moves between two
// renders of the same scan.
func (f *attFinderState) visible() []attFinderEntry {
	if f == nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(f.filter))
	var out []attFinderEntry
	for _, e := range f.entries {
		if q == "" || strings.Contains(strings.ToLower(e.name), q) ||
			strings.Contains(strings.ToLower(e.sender), q) ||
			strings.Contains(strings.ToLower(e.typ), q) {
			out = append(out, e)
		}
	}
	sortAttFinder(out, f.sort, f.desc)
	return out
}

func sortAttFinder(rows []attFinderEntry, key attSortKey, desc bool) {
	less := func(a, b attFinderEntry) bool {
		switch key {
		case attSortType:
			if a.typ != b.typ {
				return a.typ < b.typ
			}
		case attSortSize:
			if a.size != b.size {
				return a.size < b.size
			}
		case attSortSender:
			if a.sender != b.sender {
				return a.sender < b.sender
			}
		case attSortDate:
			if !a.date.Equal(b.date) {
				return a.date.Before(b.date)
			}
		default:
			if a.name != b.name {
				return a.name < b.name
			}
		}
		return attFinderEntryLess(a, b)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if desc {
			return less(rows[j], rows[i])
		}
		return less(rows[i], rows[j])
	})
}

// attFinderEntryLess is the tie-break every sort shares.
func attFinderEntryLess(a, b attFinderEntry) bool {
	if a.name != b.name {
		return a.name < b.name
	}
	if a.typ != b.typ {
		return a.typ < b.typ
	}
	if a.size != b.size {
		return a.size < b.size
	}
	if a.sender != b.sender {
		return a.sender < b.sender
	}
	if !a.date.Equal(b.date) {
		return a.date.Before(b.date)
	}
	if a.msgID != b.msgID {
		return a.msgID < b.msgID
	}
	return a.account < b.account
}

// attFinderScopeFor resolves the finder's target on the Update goroutine:
// the open folder of the active account, or every account's inbox when the
// unified inbox is open. The rows are the folder's, for sender and date.
func (m *tuiModel) attFinderScopeFor(whole bool) attFinderScope {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	name := ""
	var cache cachedir.Account
	if cfg != nil {
		cache = cfg.AccountCache
		name = string(cfg.SelectedAccount)
	}
	if isUnifiedInbox(m.currentF) {
		return attFinderScope{unified: true, whole: whole, name: "All Inboxes",
			rows: slices.Clone(m.emails)}
	}
	return attFinderScope{account: name, cache: cache, folder: m.currentF,
		whole: whole, name: m.currentF, rows: m.attFinderRows()}
}

// attFinderRows is the folder's rows, from the visible list where the search
// has not replaced it. Only sender and date are taken from it.
func (m *tuiModel) attFinderRows() []email.Email {
	if m.fuzzyGlobal || m.savedRawEmails != nil {
		return m.rawEmails
	}
	if len(m.emails) > 0 {
		return m.emails
	}
	return m.rawEmails
}

// attFinderIDs is scope's message set. Folder scope prefers the folder
// index, so messages the folder's list has loaded a page of are still
// scanned whole; with no index naming the folder, the rows on screen are
// the set. Whole-account scope is every folder index's IDs, deduplicated:
// a labeled message is scanned once.
func (m *tuiModel) attFinderIDs(scope attFinderScope) (account string, cache cachedir.Account, ids []email.ID, folders []string) {
	account, cache = scope.account, scope.cache
	if scope.whole {
		return account, cache, attFinderWholeIDs(cache), nil
	}
	folderIDs, err := folderindex.IDs(cache, scope.folder)
	if err == nil && len(folderIDs) > 0 {
		return account, cache, folderIDs, []string{scope.folder}
	}
	// No folder index names this folder: the rows' IDs are what the folder
	// shows, and each of them is already in the cache from listing it.
	seen := map[email.ID]bool{}
	for _, row := range scope.rows {
		if row.ID != "" && !seen[row.ID] {
			seen[row.ID] = true
			ids = append(ids, row.ID)
		}
	}
	return account, cache, ids, []string{scope.folder}
}

func attFinderWholeIDs(cache cachedir.Account) []email.ID {
	if cache.IsZero() {
		return nil
	}
	folders, err := folderindex.Folders(cache)
	if err != nil {
		return nil
	}
	seen := map[email.ID]bool{}
	var ids []email.ID
	for _, folder := range folders {
		ids = appendFolderIDs(ids, seen, folder, cache)
	}
	return ids
}

func appendFolderIDs(ids []email.ID, seen map[email.ID]bool, folder string, cache cachedir.Account) []email.ID {
	folderIDs, err := folderindex.IDs(cache, folder)
	if err != nil {
		return ids
	}
	for _, id := range folderIDs {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// scanAttFinder reads every cached body of the scope once and extracts its
// attachments. It runs on a tea.Cmd goroutine: it reads neither the model
// nor its rows, only the values it was handed. Sender and date come from
// the folder rows where the scan has them (they were already parsed to
// list the folder), and from the body itself otherwise — the one path that
// parses a message already parsed for its attachments, because a
// whole-account scan has no rows for most of its messages. Each message is
// still read and extracted exactly once.
func scanAttFinder(ctx context.Context, scope attFinderScope, account string, cache cachedir.Account, ids []email.ID) attFinderScan {
	known := map[email.ID]email.Email{}
	for _, row := range scope.rows {
		known[row.ID] = row
	}
	scan := attFinderScan{}
	for _, id := range ids {
		if ctx.Err() != nil {
			return attFinderScan{}
		}
		data, err := msg.Read(cache, id)
		if err != nil {
			scan.uncached++
			continue
		}
		scan.appendMessage(id, account, data, known[id])
		if scan.truncated {
			break
		}
	}
	return scan
}

// appendMessage extracts one cached body's attachments onto the scan,
// stopping at the limit.
func (s *attFinderScan) appendMessage(id email.ID, account string, data []byte, row email.Email) {
	var sender, fileDate string
	var date time.Time
	if row.ID != "" {
		sender, fileDate, date = row.FromRaw, row.FormattedDate, row.EmailDate
	} else if parsed := email.ParseReader(bytes.NewReader(data), id, ""); parsed != nil {
		sender, fileDate, date = parsed.FromRaw, parsed.FormattedDate, parsed.EmailDate
	}
	atts, _ := email.ExtractAttachments(data)
	for _, att := range atts {
		if len(s.entries) >= attFinderLimit {
			s.truncated = true
			return
		}
		s.entries = append(s.entries, attFinderEntry{
			msgID: id, account: account, name: att.Filename, typ: att.ContentType,
			size: len(att.Data), sender: sender, date: date, fileDate: fileDate,
		})
	}
}

// scanUnifiedAttFinder is scanAttFinder over every account's inbox.
func scanUnifiedAttFinder(ctx context.Context, accounts []attFinderScope) attFinderScan {
	scan := attFinderScan{}
	for _, scope := range accounts {
		if ctx.Err() != nil {
			return attFinderScan{}
		}
		_, cache, ids, _ := attFinderIDsUnified(scope)
		known := map[email.ID]email.Email{}
		for _, row := range scope.rows {
			known[row.ID] = row
		}
		for _, id := range ids {
			if ctx.Err() != nil {
				return attFinderScan{}
			}
			data, err := msg.Read(cache, id)
			if err != nil {
				scan.uncached++
				continue
			}
			scan.appendMessage(id, scope.account, data, known[id])
			if scan.truncated {
				return scan
			}
		}
	}
	return scan
}

// attFinderIDsUnified resolves one account's inbox IDs for a unified scan.
func attFinderIDsUnified(scope attFinderScope) (string, cachedir.Account, []email.ID, []string) {
	if scope.cache.IsZero() {
		return scope.account, scope.cache, nil, nil
	}
	ids, err := folderindex.IDs(scope.cache, "INBOX")
	if err != nil || len(ids) == 0 {
		return scope.account, scope.cache, nil, nil
	}
	return scope.account, scope.cache, ids, []string{"INBOX"}
}

// attFinderClient returns the client for account, the active one included,
// for a prefetch. Another account's client is built through the ClientProvider,
// as an account switch builds it; a nil result or an error leaves the fetch
// unstarted, which the caller says. "" is the active account.
func (m *tuiModel) attFinderClient(account string) mailclient.MailClient {
	if account == "" {
		return m.client
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil {
		return nil
	}
	if strings.EqualFold(account, string(cfg.SelectedAccount)) {
		return m.client
	}
	if m.client != nil && m.client.Config() != nil &&
		strings.EqualFold(account, string(m.client.Config().SelectedAccount)) {
		return m.client
	}
	for _, acc := range m.getAccounts() {
		if strings.EqualFold(acc.Name, account) {
			cfgCopy := *cfg
			cfgCopy.SelectedAccount = cfg_g.NameOf(acc)
			client, err := m.bk.clients().ForAccount(&cfgCopy, acc)
			if err != nil {
				return nil
			}
			return client
		}
	}
	return nil
}

// openAttFinder opens the finder on the open folder and starts the scan.
func (m *tuiModel) openAttFinder() (tea.Model, tea.Cmd) {
	if m.attFinder != nil && m.attFinder.open {
		return m, nil
	}
	m.attFinder = &attFinderState{
		open:       true,
		sort:       attSortName,
		scanNeeded: true,
	}
	m.saveStatus = ""
	return m, m.startAttFinderScan(false)
}

// startAttFinderScan plans the scan on the Update goroutine and runs it on a
// tea.Cmd under the loading notice, so Esc cancels it through dismissLoad.
// whole switches the scope to the account; the folder scope is the folder
// the finder was opened on, which the state keeps.
func (m *tuiModel) startAttFinderScan(whole bool) tea.Cmd {
	f := m.attFinder
	if f == nil {
		return nil
	}
	f.gen++
	gen := f.gen
	if f.cancel != nil {
		f.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.whole = whole
	f.scanNeeded = true
	scope := m.attFinderScopeFor(whole)
	f.unified = scope.unified
	f.account, f.cache, f.folder, f.name = scope.account, scope.cache, scope.folder, scope.name
	f.rows = scope.rows
	m.showLoad = loadAttFinderScan
	if scope.unified {
		return m.attFinderUnifiedScanCmd(ctx, gen, whole)
	}
	account, cache, ids, folders := m.attFinderIDs(scope)
	return func() tea.Msg {
		scan := scanAttFinder(ctx, scope, account, cache, ids)
		return attFinderScanMsg{gen: gen, scan: scan, whole: whole, folders: folders,
			account: account, cache: cache, scope: scope}
	}
}

// attFinderUnifiedScanCmd scans every account's inbox.
func (m *tuiModel) attFinderUnifiedScanCmd(ctx context.Context, gen uint64, whole bool) tea.Cmd {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	var scopes []attFinderScope
	caches := map[string]cachedir.Account{}
	if cfg != nil {
		for _, acc := range m.getAccounts() {
			accCache := cfg.AccountCacheFor(acc)
			if accCache.IsZero() || !folderindex.HasStructure(accCache) {
				continue
			}
			if meta.Check(accCache, acc.Type) != nil {
				continue
			}
			caches[acc.Name] = accCache
			scopes = append(scopes, attFinderScope{account: acc.Name, cache: accCache, folder: "INBOX",
				rows: unifiedAccountRowsOf(m, acc.Name)})
		}
	}
	folders := []string{"INBOX"}
	return func() tea.Msg {
		scan := scanUnifiedAttFinder(ctx, scopes)
		return attFinderScanMsg{gen: gen, scan: scan, whole: whole, folders: folders, unified: true,
			caches: caches, scope: attFinderScope{unified: true}}
	}
}

// unifiedAccountRowsOf is one account's rows of the unified inbox.
func unifiedAccountRowsOf(m *tuiModel, account string) []email.Email {
	var rows []email.Email
	for _, row := range m.emails {
		if strings.EqualFold(row.Account, account) {
			rows = append(rows, row)
		}
	}
	return rows
}

// attFinderScanMsg carries one finished scan to the finder.
type attFinderScanMsg struct {
	gen     uint64
	scan    attFinderScan
	whole   bool
	folders []string
	account string
	cache   cachedir.Account
	unified bool
	caches  map[string]cachedir.Account // unified: each account's cache
	scope   attFinderScope
}

// handleAttFinderMsg routes a scan or fetch reply to its handler.
func (m *tuiModel) handleAttFinderMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case attFinderScanMsg:
		return m.handleAttFinderScan(msg)
	case attFinderFetchedMsg:
		return m.handleAttFinderFetched(msg)
	}
	return m, nil
}

// handleAttFinderScan applies a scan reply, unless Esc cancelled it (the
// generation moved on) or the finder closed under it.
func (m *tuiModel) handleAttFinderScan(msg attFinderScanMsg) (tea.Model, tea.Cmd) {
	f := m.attFinder
	if f == nil || !f.open || msg.gen != f.gen {
		return m, nil
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	m.showLoad = ""
	f.entries = msg.scan.entries
	f.uncached = msg.scan.uncached
	f.truncated = msg.scan.truncated
	// The uncached bodies the header counted are recomputed from the scope
	// below; the count the scan reported is the last word until then.
	f.uncachedIDs = nil
	f.scanNeeded = false
	if msg.unified {
		f.unified = true
		f.caches = msg.caches
	} else {
		f.account, f.cache = msg.account, msg.cache
		f.unified = false
		f.caches = nil
		if msg.scope.folder != "" {
			f.folder = msg.scope.folder
		}
	}
	if msg.scope.name != "" {
		f.name = msg.scope.name
	}
	f.clampAttFinderCursor()
	return m, nil
}

// clampAttFinderCursor keeps the cursor on a visible row after a rebuild.
func (f *attFinderState) clampAttFinderCursor() {
	n := len(f.visible())
	if n == 0 {
		f.cursor = 0
		return
	}
	if f.cursor >= n {
		f.cursor = n - 1
	}
	if f.cursor < 0 {
		f.cursor = 0
	}
}

// closeAttFinder leaves the finder: no filter, scan or fetch outlives it.
func (m *tuiModel) closeAttFinder() {
	f := m.attFinder
	if f == nil {
		return
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	f.gen++
	f.open = false
	f.typing = false
	f.filter = ""
	m.attFinder = nil
}

// cancelAttFinderScan cancels the scan or fetch in flight and drops the busy
// notice, leaving the finder open on what it had. dismissLoad calls it.
func (m *tuiModel) cancelAttFinderScan() {
	f := m.attFinder
	if f == nil {
		return
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	f.gen++
	f.scanNeeded = false
	m.showLoad = ""
}

// attFinderBusy reports whether a finder's scan or fetch is in flight.
func (m *tuiModel) attFinderBusy() bool {
	return m.attFinder != nil && m.attFinder.cancel != nil
}

// fetchAttFinderMissing prefetches the scope's uncached messages. The set
// is recomputed from the scope, so a toggle since the last scan cannot
// fetch another scope's messages.
func (m *tuiModel) fetchAttFinderMissing() (tea.Model, tea.Cmd) {
	f := m.attFinder
	if f == nil || !f.open || f.typing || f.uncached == 0 {
		return m, nil
	}
	f.uncachedMissing()
	missing := f.uncachedIDs
	if len(missing) == 0 {
		m.saveStatus = "No uncached messages in this scope"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	if f.unified {
		m.saveStatus = "Fetch the missing from the account's folder; the unified inbox scans every account"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	client := m.attFinderClient(f.account)
	if client == nil {
		m.saveStatus = "No client to fetch this account's messages"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	f.gen++
	gen := f.gen
	if f.cancel != nil {
		f.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	m.showLoad = loadAttFinderFetch
	ids := slices.Clone(missing)
	return m, func() tea.Msg {
		err := client.PrefetchMessagesContext(ctx, ids)
		return attFinderFetchedMsg{gen: gen, err: err}
	}
}

// uncachedMissing recomputes the scope's messages with no cached body.
func (f *attFinderState) uncachedMissing() {
	f.uncachedIDs = nil
	if f == nil || f.cache.IsZero() || f.unified {
		return
	}
	var ids []email.ID
	if f.whole {
		ids = attFinderWholeIDs(f.cache)
	} else {
		folderIDs, err := folderindex.IDs(f.cache, f.folder)
		if err == nil && len(folderIDs) > 0 {
			ids = folderIDs
		} else {
			for _, row := range f.rows {
				ids = append(ids, row.ID)
			}
		}
	}
	seen := map[email.ID]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		if ok, _ := msg.Exists(f.cache, id); !ok {
			f.uncachedIDs = append(f.uncachedIDs, id)
		}
	}
	f.uncached = len(f.uncachedIDs)
}

// attFinderFetchedMsg reports a prefetch: its done side rescans.
type attFinderFetchedMsg struct {
	gen uint64
	err error
}

func (m *tuiModel) handleAttFinderFetched(msg attFinderFetchedMsg) (tea.Model, tea.Cmd) {
	f := m.attFinder
	if f == nil || !f.open || msg.gen != f.gen {
		return m, nil
	}
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	m.showLoad = ""
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) {
			cancelledOutcome(m, "Fetch cancelled.")
			return m, nil
		}
		m.err = fmt.Errorf("fetching missing messages: %w", msg.err)
		m.showError = true
		return m, nil
	}
	return m, m.startAttFinderScan(f.whole)
}

// attFinderAttachment re-reads entry's message and returns its attachment:
// the entry the listing shows, by position among the message's attachments.
func (f *attFinderState) attFinderAttachment(entry attFinderEntry) (email.Attachment, bool) {
	if f == nil || entry.msgID == "" {
		return email.Attachment{}, false
	}
	cache := f.cacheFor(entry.account)
	if cache.IsZero() {
		return email.Attachment{}, false
	}
	data, err := msg.Read(cache, entry.msgID)
	if err != nil {
		return email.Attachment{}, false
	}
	atts, err := email.ExtractAttachments(data)
	if err != nil {
		return email.Attachment{}, false
	}
	// The listing walked the message's attachments in extraction order;
	// find the same one by name and type, first match.
	for _, att := range atts {
		if att.Filename == entry.name && att.ContentType == entry.typ && len(att.Data) == entry.size {
			return att, true
		}
	}
	for _, att := range atts {
		if att.Filename == entry.name && att.ContentType == entry.typ {
			return att, true
		}
	}
	return email.Attachment{}, false
}

// cacheFor is the account's cache the entry was scanned from: the unified
// scope's per-account map, else the scope's one cache.
func (f *attFinderState) cacheFor(account string) cachedir.Account {
	if f == nil {
		return cachedir.Account{}
	}
	if c, ok := f.caches[account]; ok {
		return c
	}
	return f.cache
}

// openAttFinderEntry opens the cursor's attachment through the modal's path.
func (m *tuiModel) openAttFinderEntry() (tea.Model, tea.Cmd) {
	f := m.attFinder
	if f == nil || !f.open {
		return m, nil
	}
	vis := f.visible()
	if f.cursor < 0 || f.cursor >= len(vis) {
		return m, nil
	}
	entry := vis[f.cursor]
	att, ok := f.attFinderAttachment(entry)
	if !ok {
		m.saveStatus = "Attachment no longer in the cached message"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	tmpFile, err := writeTempAttachment(att)
	if err != nil {
		m.saveStatus = "Error opening: " + err.Error()
		m.saveStatusTime = time.Now()
		return m, nil
	}
	if err := m.openAttachmentFile(att, tmpFile); err != nil {
		m.saveStatus = "Error opening: " + err.Error()
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.saveStatus = "Opened in external program: " + att.Filename
	m.saveStatusTime = time.Now()
	return m, nil
}

// saveAttFinderEntry saves the cursor's attachment through the save dialog.
func (m *tuiModel) saveAttFinderEntry() (tea.Model, tea.Cmd) {
	f := m.attFinder
	if f == nil || !f.open {
		return m, nil
	}
	vis := f.visible()
	if f.cursor < 0 || f.cursor >= len(vis) {
		return m, nil
	}
	att, ok := f.attFinderAttachment(vis[f.cursor])
	if !ok {
		m.saveStatus = "Attachment no longer in the cached message"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.openAttachmentSaveDialog(att)
	return m, nil
}

// attFinderHints are the finder's clickable footer hints.
var attFinderHints = []hint{
	{"[Enter] Open", "enter"}, {"[s] Save", "s"}, {"[f] Fetch missing", "f"},
	{"[/] Filter", "/"}, {"[o] Sort", "o"}, {"[Esc] Close", "esc"},
}

// attFinderTypingHints are the footer hints while the filter is typed:
// Enter commits it, Esc clears it.
var attFinderTypingHints = []hint{
	{"Enter: done", "enter"}, {"Esc: clear", "esc"},
}

// kAttFinder owns the finder's keys. While the filter is being typed every
// key is text (Esc clears it, Enter commits it); otherwise j/k move,
// o cycles the sort, r reverses it, a toggles the account scope, / starts
// the filter, f fetches the missing, s saves and Enter opens.
func (m *tuiModel) kAttFinder(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	f := m.attFinder
	if f == nil || !f.open {
		return m, nil
	}
	s := k.String()
	if f.typing {
		switch {
		case k.Type == tea.KeyEsc || s == "esc":
			// Esc clears the filter typed so far, as the typing footer says.
			f.typing = false
			f.filter = ""
			f.cursor = 0
		case k.Type == tea.KeyEnter || s == "enter" || s == "tab" || k.Type == tea.KeyTab:
			f.typing = false
			f.cursor = 0
		case k.Type == tea.KeyBackspace || s == "backspace" || s == "ctrl+h":
			f.filter = dropLastRune(f.filter)
			f.cursor = 0
		case k.Type == tea.KeySpace:
			f.filter += " "
			f.cursor = 0
		default:
			if len(k.Runes) > 0 {
				f.filter += string(k.Runes)
				f.cursor = 0
			}
		}
		return m, nil
	}
	vis := f.visible()
	switch {
	case s == "esc" || k.Type == tea.KeyEsc || s == "q":
		if f.filter != "" {
			f.filter = ""
			f.cursor = 0
			return m, nil
		}
		m.closeAttFinder()
		return m, nil
	case s == "up" || s == "k" || k.Type == tea.KeyUp:
		if f.cursor > 0 {
			f.cursor--
		}
	case s == "down" || s == "j" || k.Type == tea.KeyDown:
		if f.cursor < len(vis)-1 {
			f.cursor++
		}
	case s == "pgup" || s == "pageup" || k.Type == tea.KeyPgUp:
		f.cursor = max(0, f.cursor-attFinderPageStep(m))
	case s == "pgdown" || s == "pgdn" || s == "pagedown" || k.Type == tea.KeyPgDown:
		f.cursor = min(max(0, len(vis)-1), f.cursor+attFinderPageStep(m))
	case s == "home" || k.Type == tea.KeyHome:
		f.cursor = 0
	case s == "end" || k.Type == tea.KeyEnd:
		f.cursor = max(0, len(vis)-1)
	case s == "/":
		f.typing = true
	case s == "o":
		f.sort = attSortKey((int(f.sort) + 1) % int(attSortDate+1))
		f.cursor = 0
	case s == "r":
		f.desc = !f.desc
		f.cursor = 0
	case s == "a":
		if f.unified {
			m.saveStatus = "The unified inbox has no whole-account toggle"
			m.saveStatusTime = time.Now()
			return m, nil
		}
		f.whole = !f.whole
		f.cursor = 0
		return m, m.startAttFinderScan(f.whole)
	case s == "f":
		return m.fetchAttFinderMissing()
	case s == "s":
		return m.saveAttFinderEntry()
	case k.Type == tea.KeyEnter || s == "enter":
		return m.openAttFinderEntry()
	case s == "h" || s == "?":
		return m.toggleHelp()
	}
	return m, nil
}

func attFinderPageStep(m *tuiModel) int {
	if m.height > 0 {
		return max(1, m.height-8)
	}
	return 10
}
