package tui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/screener"
)

// The new-sender screener view (;n on the list): the account's Screener
// folder grouped by sender, one row per sender. y approves a sender (all
// its screened messages move to the inbox with MoveEmail, and only then is
// the address recorded in approved_senders), B blocks through the existing
// block modal, l leaves the sender waiting and moves on, and z undoes an
// approval by moving the messages back and removing the approval this
// approve added. Screened mail is never trained: approve never calls
// MoveToInbox, which is the unspam path.
const loadScreenerApprove = "Approving sender..."

// screenerGroup is one sender's screened messages.
type screenerGroup struct {
	name          string
	addr          string // bare, lower-cased; "" when the message named none
	ids           []email.ID
	newestSubject string
	newest        time.Time
	repID         email.ID // the newest message, the one B acts on
}

func (g screenerGroup) display() string {
	if g.name != "" && !strings.EqualFold(g.name, g.addr) {
		return g.name + " <" + g.addr + ">"
	}
	if g.addr != "" {
		return g.addr
	}
	return g.name
}

// screenerState is the screener view's state, held in one pointer so no
// flag outlives it: nil means no screener view is open.
type screenerState struct {
	open      bool
	folder    string
	account   string
	groups    []screenerGroup
	cursor    int
	approving bool
}

func (s *screenerState) total() int {
	n := 0
	for _, g := range s.groups {
		n += len(g.ids)
	}
	return n
}

func (s *screenerState) clampCursor() {
	if len(s.groups) == 0 {
		s.cursor = 0
		return
	}
	s.cursor = max(0, min(s.cursor, len(s.groups)-1))
}

func (s *screenerState) current() (screenerGroup, bool) {
	if s == nil || len(s.groups) == 0 {
		return screenerGroup{}, false
	}
	s.clampCursor()
	return s.groups[s.cursor], true
}

type screenerLoadedMsg struct {
	account string
	folder  string
	emails  []email.Email
	err     error
}

type screenerApproveDoneMsg struct {
	addr      string
	ids       []email.ID
	moved     []email.ID
	failed    []email.ID
	err       error
	recordErr error
	added     bool
	undo      *undoBatch
}

// openScreener opens the screener view: the folder is resolved with
// screener.FolderNameFor, the groups are read from the cache at once (so
// the view is usable before the refresh command lands), and a refresh
// fetches the folder from the server off the Update goroutine.
func (m *tuiModel) openScreener() (tea.Model, tea.Cmd) {
	if m.screener != nil && m.screener.open {
		return m, nil
	}
	folder := screener.FolderName
	folderErr := false
	if m.client != nil {
		if name, err := screener.FolderNameFor(m.client); err == nil && name != "" {
			folder = name
		} else if err != nil {
			m.saveStatus = fmt.Sprintf("Screener folder: %v", err)
			m.saveStatusTime = time.Now()
			folderErr = true
		}
	}
	m.screener = &screenerState{open: true, folder: folder, account: m.activeAccountName()}
	m.screener.groups = m.screenerGroupsFromCache(folder)
	m.screener.clampCursor()
	if !folderErr {
		m.saveStatus = ""
	}
	return m, m.screenerRefreshCmd(folder)
}

func (m *tuiModel) closeScreener() {
	m.screener = nil
}

func (m *tuiModel) screenerRefreshCmd(folder string) tea.Cmd {
	client, account := m.client, m.activeAccountName()
	if client == nil {
		return nil
	}
	var cache cachedir.Account
	if cfg := client.Config(); cfg != nil {
		cache = cfg.AccountCache
	}
	return func() tea.Msg {
		ids, err := client.FetchAndDownloadEmails(label.FromServer(folder), "")
		if err != nil {
			return screenerLoadedMsg{account: account, folder: folder, err: err}
		}
		ids = unionScreenerIDs(ids, screenerFolderIDs(cache, folder))
		return screenerLoadedMsg{account: account, folder: folder, emails: screenerEmailsForIDs(client, cache, ids)}
	}
}

func unionScreenerIDs(first, second []email.ID) []email.ID {
	out := slices.Clone(first)
	seen := map[email.ID]bool{}
	for _, id := range out {
		seen[id] = true
	}
	for _, id := range second {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func screenerEmailsForIDs(client mailclient.MailClient, cache cachedir.Account, ids []email.ID) []email.Email {
	var out []email.Email
	for _, id := range ids {
		if em, ok := screenerEmailForID(client, cache, id); ok {
			out = append(out, em)
		}
	}
	return out
}

func screenerEmailForID(client mailclient.MailClient, cache cachedir.Account, id email.ID) (email.Email, bool) {
	if !cache.IsZero() {
		if em, err := msg.CachedEmail(cache, id); err == nil && em != nil {
			return *em, true
		}
	}
	if client == nil {
		return email.Email{}, false
	}
	if em, err := client.GetMessageSummary(id); err == nil && em != nil {
		return *em, true
	}
	raw, err := client.GetRawMessage(id)
	if err != nil {
		return email.Email{}, false
	}
	if em := email.ParseReader(bytes.NewReader(raw), id, ""); em != nil {
		return *em, true
	}
	return email.Email{}, false
}

func (m *tuiModel) handleScreenerLoaded(msg screenerLoadedMsg) (tea.Model, tea.Cmd) {
	if m.screener == nil || !m.screener.open || msg.account != m.screener.account {
		return m, nil
	}
	if msg.err != nil {
		if len(m.screener.groups) == 0 {
			m.saveStatus = fmt.Sprintf("Screener: could not load %s: %v", m.screener.folder, msg.err)
			m.saveStatusTime = time.Now()
		}
		return m, nil
	}
	if msg.folder != "" {
		m.screener.folder = msg.folder
	}
	m.screener.groups = groupScreenerEmails(msg.emails)
	m.screener.clampCursor()
	return m, nil
}

// screenerGroupsFromCache is the view's first groups: the folder index's
// messages for the Screener folder, read from the account cache. The
// folder the list is already on answers when it is the Screener folder.
func (m *tuiModel) screenerGroupsFromCache(folder string) []screenerGroup {
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	var cache cachedir.Account
	if cfg != nil {
		cache = cfg.AccountCache
	}
	emails := screenerCachedEmails(cache, folder)
	if len(emails) == 0 && strings.EqualFold(m.currentF, folder) {
		emails = slices.Clone(m.emails)
	}
	if len(emails) == 0 && strings.EqualFold(m.currentF, folder) {
		emails = slices.Clone(m.rawEmails)
	}
	return groupScreenerEmails(emails)
}

func screenerCachedEmails(cache cachedir.Account, folder string) []email.Email {
	ids := screenerFolderIDs(cache, folder)
	var out []email.Email
	for _, id := range ids {
		if em, err := msg.CachedEmail(cache, id); err == nil && em != nil {
			out = append(out, *em)
		}
	}
	return out
}

func screenerFolderIDs(cache cachedir.Account, folder string) []email.ID {
	if cache.IsZero() {
		return nil
	}
	if ids, err := folderindex.IDs(cache, folder); err == nil && len(ids) > 0 {
		return ids
	}
	if alt := screenerAlternateFolder(folder); alt != "" {
		if ids, err := folderindex.IDs(cache, alt); err == nil {
			return ids
		}
	}
	return nil
}

func screenerAlternateFolder(folder string) string {
	switch {
	case strings.EqualFold(folder, screener.FolderName):
		return screener.OwnFolderName
	case strings.EqualFold(folder, screener.OwnFolderName):
		return screener.FolderName
	default:
		return ""
	}
}

// screenerCount is how many messages wait in the active account's
// Screener folder, from the folder index alone -- no request -- for the
// status line. The folder is named from the cached folder list, so a
// role folder resolves to "Screener by feral" there too.
func (m *tuiModel) screenerCount() int {
	if m.screener != nil && m.screener.open {
		return m.screener.total()
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	if cfg == nil || cfg.AccountCache.IsZero() {
		return 0
	}
	folder := m.screenerFolderFromCacheNames()
	ids, err := folderindex.IDs(cfg.AccountCache, folder)
	if err != nil {
		if alt := screenerAlternateFolder(folder); alt != "" {
			ids, err = folderindex.IDs(cfg.AccountCache, alt)
		}
	}
	if err != nil {
		return 0
	}
	return len(ids)
}

func (m *tuiModel) screenerFolderFromCacheNames() string {
	names := append(slices.Clone(m.globalFolders), m.folders...)
	for _, item := range names {
		if strings.EqualFold(item.FullName, screener.FolderName) {
			if item.Role != "" {
				return screener.OwnFolderName
			}
			return item.FullName
		}
	}
	for _, item := range names {
		if strings.EqualFold(item.FullName, screener.OwnFolderName) {
			return item.FullName
		}
	}
	return screener.FolderName
}

// groupScreenerEmails folds messages into one group per sender address,
// newest message remembered per group, groups sorted by address.
func groupScreenerEmails(emails []email.Email) []screenerGroup {
	byAddr := map[string]int{}
	var groups []screenerGroup
	for i := range emails {
		em := &emails[i]
		name, addr := screenerSenderOf(em)
		pos, ok := byAddr[addr]
		if !ok {
			pos = len(groups)
			byAddr[addr] = pos
			groups = append(groups, screenerGroup{name: name, addr: addr})
		}
		addToScreenerGroup(&groups[pos], em, name)
	}
	sortScreenerGroups(groups)
	return groups
}

func addToScreenerGroup(g *screenerGroup, em *email.Email, name string) {
	g.ids = append(g.ids, em.ID)
	if g.repID == "" || em.EmailDate.After(g.newest) {
		g.repID = em.ID
		g.newest = em.EmailDate
		g.newestSubject = em.Subject
	}
	if name != "" && (g.name == "" || strings.EqualFold(g.name, g.addr)) {
		g.name = name
	}
}

func sortScreenerGroups(groups []screenerGroup) {
	slices.SortFunc(groups, func(a, b screenerGroup) int {
		if c := strings.Compare(a.addr, b.addr); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
}

func screenerSenderOf(em *email.Email) (name, addr string) {
	name, addr = extractSender(em)
	addr = strings.ToLower(strings.TrimSpace(addr))
	if addr == "" {
		addr = strings.ToLower(strings.TrimSpace(em.FromEmail))
	}
	if addr == "" {
		addr = strings.ToLower(strings.TrimSpace(em.FromRaw))
	}
	return name, addr
}

// screenerRefusal is why a screener action (approve, block) may not act
// now, or "" when it may. It is asked before anything moves or is
// recorded, so a refused action leaves no local record either.
func (m *tuiModel) screenerRefusal() string {
	switch {
	case m.isDryRun():
		return "🔒 --dry-run: Screener actions would move mail and record it; nothing was done"
	case m.isReadOnly():
		return "🔒 Read-Only Mode: Screener actions are refused (no server changes)"
	case m.client != nil && mailclient.Refuses(m.client):
		return "🔒 Read-Only Mode: this account refuses changes; Screener actions are refused"
	case m.screener != nil && m.accountRefusesChanges(m.screener.account):
		return fmt.Sprintf("🔒 Account %q is read-only; Screener actions are refused", m.screener.account)
	case m.screener != nil && m.lockedFolders[strings.ToLower(m.screener.folder)]:
		return fmt.Sprintf("🔒 Folder %q is locked read-only; Screener actions are refused", m.screener.folder)
	default:
		return ""
	}
}

func (m *tuiModel) refuseScreenerAction() bool {
	why := m.screenerRefusal()
	if why == "" {
		return false
	}
	// A refusal is not an error: show it on the screener's status line,
	// never as the red error banner with a retry offer.
	m.err, m.showError = nil, false
	m.screenerStatus(why)
	return true
}

func (m *tuiModel) screenerStatus(text string) {
	m.saveStatus = text
	m.saveStatusTime = time.Now()
}

func (m *tuiModel) approveScreenerSender() (tea.Model, tea.Cmd) {
	s := m.screener
	if s == nil || !s.open || s.approving {
		return m, nil
	}
	g, ok := s.current()
	if !ok {
		m.screenerStatus("Nothing to approve: no senders are waiting in Screener.")
		return m, nil
	}
	if m.refuseScreenerAction() {
		return m, nil
	}
	if m.client == nil {
		m.screenerStatus("Approve failed: no mail client is configured.")
		return m, nil
	}
	client := m.client
	folder := s.folder
	inbox := client.InboxFolder()
	s.approving = true
	m.showLoad = loadScreenerApprove
	m.loadEscNoted = false
	m.showError = false
	m.err = nil
	return m, func() tea.Msg { return screenerApproveCmd(client, folder, inbox, g) }
}

// screenerApproveCmd moves every message of one sender from the Screener
// folder to the inbox, and only after that move succeeds records the
// sender as approved. Off the Update goroutine.
func screenerApproveCmd(client mailclient.MailClient, folder string, inbox label.Folder, g screenerGroup) screenerApproveDoneMsg {
	done := screenerApproveDoneMsg{addr: g.addr, ids: slices.Clone(g.ids)}
	if mailclient.Refuses(client) {
		done.err = errors.New("this account is read-only")
		done.failed = slices.Clone(g.ids)
		return done
	}
	// What moved is undoable however the approve ends: a partial move or a
	// failed record used to leave the moved messages out of the undo stack,
	// so z reached past them to an older action.
	if err := client.MoveEmail(g.ids, label.FromServer(folder), inbox); err != nil {
		done.err = err
		done.moved = mailclient.AcceptedIDs(g.ids, err)
		done.failed = screenerFailedIDs(g.ids, err)
		done.undo = screenerUndo(client, folder, inbox, done.moved)
		return done
	}
	done.moved = slices.Clone(g.ids)
	done.undo = screenerUndo(client, folder, inbox, done.moved)
	added, err := recordApprovedSender(client.Config(), g.addr)
	if err != nil {
		done.recordErr = err
		return done
	}
	done.added = added
	done.undo.approvedSender = g.addr
	done.undo.approvedAdded = added
	return done
}

// screenerUndo is the batch that moves what an approve moved back to the
// Screener folder, or nil when nothing moved.
func screenerUndo(client mailclient.MailClient, folder string, inbox label.Folder, moved []email.ID) *undoBatch {
	if len(moved) == 0 {
		return nil
	}
	batch := newUndoBatch(client, inbox, label.FromServer(folder), slices.Clone(moved))
	return &batch
}

func screenerFailedIDs(ids []email.ID, err error) []email.ID {
	var partial *mailclient.PartialMoveError
	if errors.As(err, &partial) {
		return slices.Clone(partial.Failed)
	}
	return slices.Clone(ids)
}

func (m *tuiModel) handleScreenerApproveDone(msg screenerApproveDoneMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	m.loadEscNoted = false
	if m.screener != nil {
		m.screener.approving = false
		m.screenerDropIDs(msg.moved)
	}
	if msg.recordErr != nil {
		text := fmt.Sprintf("Approved sender %s: moved %d message(s) to the inbox, but the sender was not recorded as approved: %v",
			msg.addr, len(msg.moved), msg.recordErr)
		m.err = errors.New(text)
		m.showError = true
		m.screenerStatus(text + m.recordScreenerUndo(msg.undo))
		return m, nil
	}
	if msg.err != nil {
		text := screenerApproveErrorText(msg)
		m.err = errors.New(text)
		m.showError = true
		m.screenerStatus(text + m.recordScreenerUndo(msg.undo))
		return m, nil
	}
	text := fmt.Sprintf("Approved %s: moved %d message(s) to the inbox", msg.addr, len(msg.moved))
	m.screenerStatus(text + m.recordScreenerUndo(msg.undo))
	if len(msg.moved) > 0 {
		return m, m.withFolderRefresh(nil)
	}
	return m, nil
}

// recordScreenerUndo records the undo batch of an approve that moved
// anything, and returns the hint recordUndo adds to the status line.
func (m *tuiModel) recordScreenerUndo(batch *undoBatch) string {
	if batch == nil {
		return ""
	}
	return m.recordUndo(undoEntry{verb: "Approved", batches: []undoBatch{*batch}})
}

func screenerApproveErrorText(msg screenerApproveDoneMsg) string {
	failed := strings.Join(email.IDStrings(msg.failed), ", ")
	if failed == "" {
		failed = strings.Join(email.IDStrings(msg.ids), ", ")
	}
	if len(msg.moved) > 0 {
		return fmt.Sprintf("Approve %s partly failed: moved %d of %d message(s); not moved: %s (%v); sender not recorded as approved",
			msg.addr, len(msg.moved), len(msg.ids), failed, msg.err)
	}
	return fmt.Sprintf("Approve %s failed: no message moved; not moved: %s (%v); sender not recorded as approved",
		msg.addr, failed, msg.err)
}

func (m *tuiModel) screenerDropIDs(ids []email.ID) {
	if m.screener == nil || len(ids) == 0 {
		return
	}
	drop := make(map[email.ID]bool, len(ids))
	for _, id := range ids {
		drop[id] = true
	}
	groups := m.screener.groups
	for i := range groups {
		groups[i].ids = slices.DeleteFunc(groups[i].ids, func(id email.ID) bool { return drop[id] })
		m.refreshScreenerRepresentative(&groups[i])
	}
	m.screener.groups = slices.DeleteFunc(groups, func(g screenerGroup) bool { return len(g.ids) == 0 })
	m.screener.clampCursor()
}

// refreshScreenerRepresentative recomputes a group's representative and
// newest message from the IDs it still holds when the message they named
// has been dropped (a partial approve moved the newest one): B must act
// on a message still waiting, not one already in the inbox.
func (m *tuiModel) refreshScreenerRepresentative(g *screenerGroup) {
	if len(g.ids) == 0 || (g.repID != "" && slices.Contains(g.ids, g.repID)) {
		return
	}
	cfg := m.Config()
	if cfg == nil {
		cfg = m.cfg
	}
	var cache cachedir.Account
	if cfg != nil {
		cache = cfg.AccountCache
	}
	rep := email.ID("")
	var newest time.Time
	subject := ""
	for _, id := range g.ids {
		em, ok := screenerEmailForID(m.client, cache, id)
		if !ok {
			continue
		}
		if rep == "" || em.EmailDate.After(newest) {
			rep, newest, subject = id, em.EmailDate, em.Subject
		}
	}
	if rep == "" {
		rep = g.ids[0]
	}
	g.repID, g.newest, g.newestSubject = rep, newest, subject
}

// blockScreenerSender opens the existing block modal for the sender under
// the cursor, after the same refusals approve has. The block itself --
// its modal, its config write and its move, in that order -- is the
// existing path's, unchanged.
func (m *tuiModel) blockScreenerSender() (tea.Model, tea.Cmd) {
	s := m.screener
	if s == nil || !s.open || s.approving {
		return m, nil
	}
	if _, ok := s.current(); !ok {
		m.screenerStatus("Nothing to block: no senders are waiting in Screener.")
		return m, nil
	}
	if m.refuseScreenerAction() {
		return m, nil
	}
	return m.promptBlockSender()
}

// promptBlockScreenerSender is promptBlockSender on the screener view:
// the sender under the cursor is the group, and the message the existing
// block path files for Spam or Trash is its newest one.
func (m *tuiModel) promptBlockScreenerSender() (tea.Model, tea.Cmd) {
	g, ok := m.screener.current()
	if !ok || g.repID == "" {
		return m, nil
	}
	if m.messageRefusesChanges(g.repID) {
		return m, m.showReadOnlyWould("block the sender of", 1, "")
	}
	if g.addr == "" {
		m.err = fmt.Errorf("cannot block sender: email address not found for message %s", g.repID)
		m.showError = true
		return m, nil
	}
	m.blockSenderName = g.name
	if m.blockSenderName == "" {
		m.blockSenderName = g.addr
	}
	m.blockSenderEmail = g.addr
	m.blockMessageID = g.repID
	m.blockModalOpen = true
	return m, nil
}

// recordApprovedSender adds addr to the account's approved_senders
// through cfg_g's single writer, reporting whether this call added it.
func recordApprovedSender(cfg *cfg_g.Config, addr string) (bool, error) {
	return setApprovedSender(cfg, addr, true)
}

func removeApprovedSender(cfg *cfg_g.Config, addr string) (bool, error) {
	return setApprovedSender(cfg, addr, false)
}

func setApprovedSender(cfg *cfg_g.Config, addr string, add bool) (bool, error) {
	addr = normalizeApprovedAddr(addr)
	if cfg == nil || addr == "" {
		return false, errors.New("no address to record as an approved sender")
	}
	account, file, path, err := approvedSenderTarget(cfg)
	if err != nil {
		return false, err
	}
	changed, list := screenerApprovedChange(account.ApprovedSenders, addr, add)
	if !changed {
		syncApprovedSenders(cfg, account.Name, list)
		return false, nil
	}
	account.ApprovedSenders = list
	if err := cfg_g.SaveConfigFile(path, file); err != nil {
		return false, err
	}
	syncApprovedSenders(cfg, account.Name, list)
	return true, nil
}

func normalizeApprovedAddr(addr string) string {
	addr = strings.ToLower(strings.TrimSpace(addr))
	addr = strings.Trim(addr, "<>")
	if name, bare := extractSender(&email.Email{FromRaw: addr}); bare != "" {
		_ = name
		addr = strings.ToLower(bare)
	}
	return addr
}

func screenerApprovedChange(list []string, addr string, add bool) (bool, []string) {
	present := false
	for _, s := range list {
		if strings.EqualFold(s, addr) {
			present = true
		}
	}
	if add && present || !add && !present {
		return false, slices.Clone(list)
	}
	if add {
		return true, append(slices.Clone(list), addr)
	}
	var out []string
	for _, s := range list {
		if !strings.EqualFold(s, addr) {
			out = append(out, s)
		}
	}
	return true, out
}

// approvedSenderTarget is the account whose approved list is being
// changed, as a FileConfig to save it in: the one a config load resolved,
// or -- only when no config file exists yet -- one built from the
// in-memory accounts, so a first run records instead of failing.
func approvedSenderTarget(cfg *cfg_g.Config) (*cfg_acc.AccountConfig, *cfg_g.FileConfig, string, error) {
	resolved, err := cfg_g.Resolve(cfg)
	if err == nil {
		return resolved.Account, resolved.File, resolved.Path, nil
	}
	_, path, perr := cfg_g.ResolveConfigPath(cfg)
	if perr != nil {
		return nil, nil, "", err
	}
	if _, serr := os.Stat(path); !errors.Is(serr, os.ErrNotExist) {
		return nil, nil, "", err
	}
	accounts := slices.Clone(cfg.Accounts)
	idx := screenerAccountIndex(accounts, string(cfg.SelectedAccount))
	if idx < 0 {
		return nil, nil, "", err
	}
	file := &cfg_g.FileConfig{Accounts: &accounts}
	return &accounts[idx], file, path, nil
}

func screenerAccountIndex(accounts []cfg_acc.AccountConfig, selected string) int {
	for i := range accounts {
		if strings.EqualFold(accounts[i].Name, selected) {
			return i
		}
	}
	if len(accounts) == 1 {
		return 0
	}
	return -1
}

func syncApprovedSenders(cfg *cfg_g.Config, account string, list []string) {
	if cfg == nil {
		return
	}
	for i := range cfg.Accounts {
		if strings.EqualFold(cfg.Accounts[i].Name, account) {
			cfg.Accounts[i].ApprovedSenders = slices.Clone(list)
			return
		}
	}
}

// kScreener owns the screener view's keys: j/k and the arrows move, y
// approves, B blocks, l leaves the sender waiting and moves on, z undoes
// the last approval (the list's undo action), Esc and q close.
func (m *tuiModel) kScreener(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	s := m.screener
	if s == nil || !s.open {
		return m, nil
	}
	key := k.String()
	if key == "esc" && m.showError {
		m.showError = false
		m.err = nil
		return m, nil
	}
	switch {
	case key == "esc" || k.Type == tea.KeyEsc || key == "q":
		m.closeScreener()
		return m, nil
	case s.approving:
		return m, nil
	case key == "down" || key == "j" || k.Type == tea.KeyDown:
		m.screenerMove(1)
	case key == "up" || key == "k" || k.Type == tea.KeyUp:
		m.screenerMove(-1)
	case key == "pgdown" || key == "pagedown" || k.Type == tea.KeyPgDown:
		m.screenerMove(screenerPageStep(m))
	case key == "pgup" || key == "pageup" || k.Type == tea.KeyPgUp:
		m.screenerMove(-screenerPageStep(m))
	case key == "home" || k.Type == tea.KeyHome:
		s.cursor = 0
	case key == "end" || k.Type == tea.KeyEnd:
		s.cursor = max(0, len(s.groups)-1)
	case key == "y":
		return m.approveScreenerSender()
	case key == "B":
		return m.blockScreenerSender()
	case key == "l":
		if g, ok := s.current(); ok {
			m.screenerStatus(fmt.Sprintf("Left %s waiting in Screener", g.display()))
		}
		m.screenerMove(1)
	case m.keyAction(groupList, k) == "undo":
		return m.undoLast()
	case key == "h" || key == "?":
		return m.toggleHelp()
	}
	s.clampCursor()
	return m, nil
}

func (m *tuiModel) screenerMove(delta int) {
	if m.screener == nil {
		return
	}
	m.screener.cursor += delta
	m.screener.clampCursor()
}

func screenerPageStep(m *tuiModel) int {
	if m.height > 8 {
		return m.height - 8
	}
	return 10
}
