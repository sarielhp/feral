package tui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/organize"
	"github.com/sarielhp/feral/pgp"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/scan"
	"github.com/sarielhp/feral/spam"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

func (m *tuiModel) Config() *cfg_g.Config {
	if m.client != nil {
		return m.client.Config()
	}
	return nil
}

func (m *tuiModel) isAccountReadOnly() bool {
	if m.client != nil && mailclient.Refuses(m.client) {
		return true
	}
	if m.Config() != nil && m.Config().ReadOnly {
		return true
	}
	if m.cfg != nil && m.cfg.ReadOnly {
		return true
	}
	accounts := m.getAccounts()
	idx := m.currentAccountIndex()
	if idx >= 0 && idx < len(accounts) {
		return accounts[idx].ReadOnly
	}
	return false
}

func (m *tuiModel) isCurrentFolderReadOnly() bool {
	if m.isAccountReadOnly() {
		return true
	}
	if m.lockedFolders != nil && m.lockedFolders[strings.ToLower(m.currentF)] {
		return true
	}
	accounts := m.getAccounts()
	idx := m.currentAccountIndex()
	if idx >= 0 && idx < len(accounts) {
		return accounts[idx].IsFolderReadOnly(m.currentF)
	}
	return false
}

// isDryRun reports whether the session reports changes instead of making
// them, local writes included.
func (m *tuiModel) isDryRun() bool {
	return (m.cfg != nil && m.cfg.DryRun) || (m.Config() != nil && m.Config().DryRun)
}

func (m *tuiModel) isReadOnly() bool {
	return m.isCurrentFolderReadOnly()
}

// accountRefusesChanges reports whether the named account refuses server
// changes: the session is read-only, the account is marked read-only, it
// is an imap account (read-only by construction), or it is the active
// account and its client refuses them. An empty name asks about the
// active account. This is the config-side answer for an account whose
// client has not been built yet; once a command has resolved the client
// it asks mailclient.Refuses directly.
func (m *tuiModel) accountRefusesChanges(name string) bool {
	if m.cfg != nil && m.cfg.ReadOnly {
		return true
	}
	if name == "" || (m.client != nil && m.client.Config() != nil && strings.EqualFold(string(m.client.Config().SelectedAccount), name)) {
		if m.isAccountReadOnly() {
			return true
		}
	}
	if name == "" {
		return false
	}
	for _, acc := range m.getAccounts() {
		if strings.EqualFold(acc.Name, name) {
			return acc.RefusesChanges()
		}
	}
	return false
}

// messageRefusesChanges reports whether the account the message belongs
// to refuses server changes. In the unified inbox that is not the active
// account: acting on a read-only account's message through the active
// account's writable gate let the move be simulated and the local cache
// records written for it. A message with no known account falls back to
// the active account's answer, folder locks included.
func (m *tuiModel) messageRefusesChanges(id email.ID) bool {
	if row := m.findEmailByID(id); row != nil && row.Account != "" {
		return m.accountRefusesChanges(row.Account)
	}
	return m.isReadOnly()
}

func (m *tuiModel) Init() tea.Cmd {
	if m.standaloneCompose {
		return m.initStandaloneComposeCmd()
	}
	m.lastTime = time.Now()
	m.lastCheckTime = time.Now()
	m.lastActivityTime = time.Now()
	var cmds []tea.Cmd
	cmds = append(cmds, tea.Tick(time.Second*10, func(time.Time) tea.Msg { return timeTickMsg{} }))
	cmds = append(cmds, m.bgFetchFoldersCmd())
	if m.currentF != "" {
		if len(m.emails) == 0 {
			m.showLoad = "Downloading..."
		}
		cmds = append(cmds, m.loadEmailsCmd(m.currentF))
	} else {
		m.showLoad = "Downloading..."
		cmds = append(cmds, m.bgFetchFoldersCmd())
	}
	return tea.Batch(cmds...)
}

// refreshFoldersCmd asks the account for its folder list after a change that
// may affect the tree (a move, delete, spam, archive, snooze, undo, or R).
// At most one fetch is in flight; another request made meanwhile is coalesced
// into one pending fetch started when the current one lands. This keeps a
// folder fetch -- a request per label on Gmail -- off the read/flag paths and
// bounded under a burst of actions.
func (m *tuiModel) refreshFoldersCmd() tea.Cmd {
	if m.client == nil {
		return nil
	}
	if m.foldersFetching {
		m.foldersFetchPending = true
		return nil
	}
	m.foldersFetching = true
	m.foldersFetchPending = false
	m.foldersFetchGen++
	client := m.client
	gen := m.foldersFetchGen
	return func() tea.Msg {
		items, err := client.GetLabelItems()
		return foldersLoadedMsg{folders: items, err: err, client: client, gen: gen}
	}
}

func (m *tuiModel) bgFetchFoldersCmd() tea.Cmd {
	return m.refreshFoldersCmd()
}

// withFolderRefresh combines cmd with a folder-list refresh request, so a
// done handler returns both its own follow-up and the coalesced refresh.
func (m *tuiModel) withFolderRefresh(cmd tea.Cmd) tea.Cmd {
	fetch := m.refreshFoldersCmd()
	if fetch == nil {
		return cmd
	}
	if cmd == nil {
		return fetch
	}
	return tea.Batch(cmd, fetch)
}

func (m *tuiModel) loadEmailsCmd(folder string) tea.Cmd {
	m.lastCheckTime = time.Now()
	return m.loadEmailsWithSilentOption(folder, false)
}

func (m *tuiModel) bgCheckNewMailCmd(folder string) tea.Cmd {
	return m.loadEmailsWithSilentOption(folder, true)
}

func (m *tuiModel) loadEmailsWithSilentOption(folder string, silentErr bool) tea.Cmd {
	if isUnifiedInbox(folder) {
		return m.loadUnifiedEmailsCmd()
	}
	client := m.client
	// Never under read-only: the read-only client simulates the mark, and
	// confirming it would drop a mark the server never saw.
	retry := !m.isAccountReadOnly()
	gen := m.flagGen
	return func() tea.Msg {
		if client == nil || client.Config() == nil {
			return bgCheckDoneMsg{folder: folder, foreground: !silentErr}
		}
		if retry {
			retryPendingReads(client)
		}
		cacheDir := client.Config().AccountCache
		slog.Info("loadEmailsCmd: calling FetchAndDownloadEmails", slog.String("folder", folder), slog.String("cacheDir", cacheDir.Path()))
		ids, err := client.FetchAndDownloadEmails(label.FromServer(folder), "")
		if err != nil {
			if silentErr {
				slog.Warn("bgCheckNewMailCmd: FetchAndDownloadEmails failed", slog.String("folder", folder), slog.Any("error", err))
				return bgCheckDoneMsg{folder: folder, err: err}
			}
			slog.Error("loadEmailsCmd: FetchAndDownloadEmails failed", slog.String("folder", folder), slog.Any("error", err))
			return errMsg{err: err}
		}
		// Locals, not model fields: this runs on a tea.Cmd goroutine, and the key
		// handlers write these same maps from Update.
		isRead := cache.LoadReadState(cacheDir)
		isReplied := cache.LoadRepliedState(cacheDir)
		var msgs []email.Email
		var classifyIDs []email.ID
		// Sent and Drafts hold the user's own mail: no verdict, and any cached one is cleared.
		authored := organize.IsAuthoredFolder(client, label.FromServer(folder))
		stamp := scan.Stamp(client.Config())
		for _, id := range ids {
			if authored {
				_ = msg.ForgetEvidence(cacheDir, id)
			}
			// A message that will not load is left out rather than shown as an
			// error row: the TUI is a browser, not a listing.
			var em *email.Email
			var err error
			if authored {
				em, err = msg.CachedEmailRecipient(cacheDir, id)
			} else {
				em, err = msg.CachedEmail(cacheDir, id)
			}
			if err != nil {
				continue
			}
			em.IsAuthored = authored
			em.IsRead = isRead[id]
			em.IsReplied = isReplied[id]
			needsClassify := !authored
			if info, infoErr := msg.GetInfo(cacheDir, id); infoErr == nil && !authored {
				needsClassify = info.NeedsScan(stamp)
			}
			if needsClassify {
				classifyIDs = append(classifyIDs, id)
			}
			msgs = append(msgs, *em)
		}
		sortEmailsByDateThenID(msgs)
		return emailsLoadedMsg{
			client:      client,
			folder:      folder,
			emails:      msgs,
			classifyIDs: classifyIDs,
			isRead:      isRead,
			isReplied:   isReplied,
			flagGen:     gen,
		}
	}
}

func (m *tuiModel) canCheckNewMail() bool {
	if m.client == nil || m.client.Config() == nil {
		return false
	}
	if m.standaloneCompose || m.done || m.exitPending {
		return false
	}
	if m.currentF == "" || isSearchView(m.currentF) || isVirtualView(m.currentF) {
		return false
	}
	if m.bgCheckingMail || m.showLoad != "" {
		return false
	}
	if m.mode == modeCompose || m.inSearch {
		return false
	}
	if m.treeOpen || m.accountOverlayOpen || m.menuOpen || m.spamMenuOpen || m.blockModalOpen || m.removeConfirm != nil {
		return false
	}
	return true
}

func (m *tuiModel) handleTimeTick() (tea.Model, tea.Cmd) {
	m.lastTime = time.Now()
	m.cleanupIsReadMap()
	m.settleDetachedReads(m.lastTime)
	cmds := []tea.Cmd{
		tea.Tick(time.Second*10, func(time.Time) tea.Msg { return timeTickMsg{} }),
	}
	if m.relayCheckDue(m.lastTime) {
		cmds = append(cmds, m.startRelayCheck(m.lastTime))
	}
	if time.Since(m.lastCheckTime) >= autoRefreshInterval && m.canCheckNewMail() {
		m.lastCheckTime = time.Now()
		m.bgCheckingMail = true
		cmds = append(cmds, m.bgCheckNewMailCmd(m.currentF))
	}
	return m, tea.Batch(cmds...)
}

// bgClassifyCmd scores ids on the account on screen now, whichever is on
// screen when the command runs.
func (m *tuiModel) bgClassifyCmd(ids []email.ID) tea.Cmd {
	if len(ids) == 0 || m.client == nil {
		return func() tea.Msg { return classifyDoneMsg{} }
	}
	config, rep := m.client.Config(), report.Or(m.rep)
	return func() tea.Msg {
		slog.Info("Background classification starting", slog.Int("count", len(ids)))
		_, _, _, err := scan.Emails(rep, ids, config, "")
		if err != nil {
			slog.Error("Background classification failed", slog.Any("error", err))
		} else {
			slog.Info("Background classification complete", slog.Int("count", len(ids)))
		}
		return classifyDoneMsg{}
	}
}

// loadDetailCmd plans on the Update goroutine which account holds id; the
// command reads neither m.currentF nor the rows.
func (m *tuiModel) loadDetailCmd(id email.ID) tea.Cmd {
	// A message-view filter was typed for the message being replaced.
	m.endDetailFilter()
	m.openID, m.detailID, m.openGone, m.openAccount = id, "", "", ""
	owner := m.ownerKey(id)
	m.openAccount, _ = splitScope(owner)
	m.attachments = nil
	plan := m.planAction([]email.ID{id}, m.currentF)
	return func() tea.Msg {
		client, err := m.targetClient(plan, id)
		if err != nil {
			return detailMsg{id: id, owner: owner, headers: "(Unavailable)", body: "(Could not resolve this message's account: " + err.Error() + ")"}
		}
		data, err := client.GetRawMessage(id)
		if err != nil {
			return detailMsg{id: id, owner: owner, headers: "(Unavailable)", body: "(Could not retrieve this message: " + err.Error() + ")"}
		}
		if _, err = mail.ReadMessage(bytes.NewReader(data)); err != nil {
			return detailMsg{id: id, owner: owner, headers: "(Parse error)", body: err.Error()}
		}

		// PGP runs before the body is read: for an encrypted message there is
		// no body to read until it has been decrypted, and the decrypted
		// entity -- not the multipart envelope -- is what carries the
		// attachments.
		processed := pgp.Process(context.Background(), data, pgp.Options{Verify: true, Decrypt: true})
		atts, _ := email.ExtractAttachments(processed.Raw)
		// The detail renderer wraps at the current viewport width after
		// compacting links; prewrapping here can damage URLs and spacing.
		return detailMsg{id: id, owner: owner, original: sha256.Sum256(data), fields: email.HeaderFields(data), body: detailBody(processed), attachments: atts, crypto: processed.Status}
	}
}

// detailBody is the text of a message after the PGP layer: the plaintext when
// the message was decrypted or was an inline signature, and the message's own
// plain part otherwise.
func detailBody(processed pgp.Result) string {
	if processed.Body != "" {
		return email.EmbedOSC8Hyperlinks(email.StripEscapeSequences(processed.Body))
	}
	msg, err := mail.ReadMessage(bytes.NewReader(processed.Raw))
	if err != nil {
		return ""
	}
	body, _ := email.ExtractPlainBodyText(msg)
	return email.EmbedOSC8Hyperlinks(body)
}

// cmdArchive takes a plan made on the Update goroutine rather than reading
// m.currentF or the rows inside the closure. This runs on a tea.Cmd goroutine,
// so reading the field there picked up whatever folder the user had navigated
// to by the time the network call ran -- and that value is sent as the move's
// *source* label, which on Gmail removes the wrong label.
func (m *tuiModel) cmdArchive(id email.ID, plan actionPlan) tea.Cmd {
	return func() tea.Msg {
		client, realSrc, err := m.target(plan, id)
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		if mailclient.Refuses(client) {
			return errMsg{id: plan.key(id), err: readOnlyWould("archive", 1, "")}
		}
		tgt, err := m.bk.folders().ResolveArchiveTarget(client)
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		// The index and the stale classification are reconciled by
		// CheckingMailClient, which wraps this client and owns that job for
		// every caller. Doing it again here was not merely redundant: the
		// decorator skips reconciliation under --read-only, because the move
		// was only simulated, and this copy did not -- so the cache recorded a
		// move the server never made.
		if err := client.MoveEmail([]email.ID{id}, label.FromServer(realSrc), tgt); err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		undo := newUndoBatch(client, tgt, label.FromServer(realSrc), []email.ID{id})
		return archiveDoneMsg{id: plan.key(id), undo: &undo}
	}
}

// cmdSpam marks a message as spam, through the same path as `spam mark`. The
// undo it reports moves the message back from the spam folder to the folder
// it was taken from, named as archive and delete name it, and puts back the
// override the mark dropped with the cached copy. Whether the mark moved it
// at all is decided as the mark decides it, from the folder the cache places
// it in.
func (m *tuiModel) cmdSpam(id email.ID, plan actionPlan) tea.Cmd {
	return func() tea.Msg {
		client, err := m.targetClient(plan, id)
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		if mailclient.Refuses(client) {
			return errMsg{id: plan.key(id), err: readOnlyWould("mark as spam", 1, "")}
		}
		_, source, srcErr := m.target(plan, id)
		cfg := client.Config()
		// Existence is all this needs; reading the body to find out wasted the
		// read.
		// A message missing from the cache is a failure, as the bulk path
		// (moveAllSpam) has it: reporting it done used to drop the row as
		// if it had been marked, when nothing had moved.
		ok, existsErr := msg.Exists(cfg.AccountCache, id)
		if existsErr != nil {
			return errMsg{id: plan.key(id), err: existsErr}
		}
		if !ok {
			return errMsg{id: plan.key(id), err: fmt.Errorf("message %s is not in the local cache", id)}
		}
		_, from, findErr := cache.FindCachedEmailByID(cfg.AccountCache, string(id))
		prior := priorOverrides(cfg.AccountCache, []email.ID{id})
		trained, err := spam.MarkByIDTrained(report.Or(m.rep), client, cfg, string(id))
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		dest, destErr := m.bk.folders().ResolveSpamTarget(client)
		if cfg.ReadOnly || mailclient.IsSpamFolder(client, from) {
			// Nothing moved: a read-only mark rates nothing, and a message
			// already in the spam folder is learned, not moved.
			return spamDoneMsg{id: plan.key(id)}
		}
		if findErr != nil || srcErr != nil || destErr != nil {
			// The mark moved it, but nothing says where it went or came
			// from: a blocked batch stands for it on the undo stack, as a
			// bulk report's does, so z says so instead of reaching past it.
			why := destErr
			if why == nil {
				why = findErr
			}
			if why == nil {
				why = srcErr
			}
			undo := newUndoBatch(client, dest, label.FromServer(source), []email.ID{id})
			undo.overrides = prior
			undo.training = map[email.ID]spam.Training{id: trained}
			undo.blocked = "where the spam mark filed the message is unknown: " + why.Error()
			return spamDoneMsg{id: plan.key(id), undo: &undo}
		}
		undo := newUndoBatch(client, dest, label.FromServer(source), []email.ID{id})
		undo.overrides = prior
		undo.training = map[email.ID]spam.Training{id: trained}
		return spamDoneMsg{id: plan.key(id), undo: &undo}
	}
}

// unspamMinDuration keeps the unspam indicator visible briefly during interactive
// use; TestMain sets it to 0 so tests do not sleep a second per unspam.
var unspamMinDuration = time.Second

// cmdUnspam unspams through the account that holds the message, as cmdSpam
// resolves it: in a unified inbox the active client does not hold the id.
func (m *tuiModel) cmdUnspam(id email.ID, plan actionPlan) tea.Cmd {
	return func() tea.Msg {
		client, err := m.targetClient(plan, id)
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		if mailclient.Refuses(client) {
			return errMsg{id: plan.key(id), err: readOnlyWould("unspam", 1, "")}
		}
		startTime := time.Now()
		// Quiet keeps the CLI's step-by-step lines, which name the raw ID,
		// off the status line; handleUnspamDone reports the outcome.
		cfg := *client.Config()
		cfg.Quiet = true
		err = spam.UnspamByID(report.Or(m.rep), client, &cfg, string(id))
		elapsed := time.Since(startTime)
		if elapsed < unspamMinDuration {
			time.Sleep(unspamMinDuration - elapsed)
		}
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		return unspamDoneMsg{id: plan.key(id)}
	}
}

// cmdDelete takes a plan; see cmdArchive.
func (m *tuiModel) cmdDelete(id email.ID, plan actionPlan) tea.Cmd {
	return func() tea.Msg {
		client, realSrc, err := m.target(plan, id)
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		if mailclient.Refuses(client) {
			return errMsg{id: plan.key(id), err: readOnlyWould("delete", 1, "")}
		}
		cfg := client.Config()
		cd := cfg.AccountCache
		prior := priorOverrides(cd, []email.ID{id})
		tgt, err := m.bk.folders().ResolveTrashTarget(client)
		if err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		// As in cmdArchive, the index is CheckingMailClient's job.
		if err := client.MoveEmail([]email.ID{id}, label.FromServer(realSrc), tgt); err != nil {
			return errMsg{id: plan.key(id), err: err}
		}
		// The cached body goes only when the server accepted the move; dropping
		// it after a refusal would hide a message that is still in the folder.
		_ = msg.Delete(cd, id)
		undo := newUndoBatch(client, tgt, label.FromServer(realSrc), []email.ID{id})
		undo.overrides = prior
		return deleteDoneMsg{id: plan.key(id), undo: &undo}
	}
}

// clearFolderRows empties the list before another folder's cache loads, so a
// folder with no cached index shows no rows from the folder left and the
// download notice can take over the empty list.
func (m *tuiModel) clearFolderRows() {
	m.rawEmails = nil
	m.emails = nil
	m.eIdx = 0
	m.selectedID = ""
	m.rowsBeforeFilter = 0
	m.indexStart = 0
	m.folderJustChanged = true
}

func (m *tuiModel) loadCachedEmailsForFolder(folder string) {
	m.restoreSortOnLeavingConversation(folder)
	if isUnifiedInbox(folder) {
		m.loadUnifiedCachedEmails()
		return
	}
	if m.client == nil {
		slog.Warn("loadCachedEmailsForFolder: client is nil")
		return
	}
	if m.client.Config() == nil {
		slog.Warn("loadCachedEmailsForFolder: client config is nil")
		return
	}
	cacheDir := m.client.Config().AccountCache
	slog.Info("loadCachedEmailsForFolder starting", slog.String("folder", folder), slog.String("cacheDir", cacheDir.Path()))

	if !folderindex.HasStructure(cacheDir) {
		slog.Info("loadCachedEmailsForFolder: cache structure not found, skipping")
		return
	}

	ids, err := folderindex.IDs(cacheDir, folder)
	if err != nil {
		slog.Info("loadCachedEmailsForFolder: no folder index", slog.String("folder", folder))
		return
	}
	var cachedEmails []email.Email
	authored := organize.IsAuthoredFolder(m.client, label.FromServer(folder))
	for _, id := range ids {
		if em, ok := m.loadCachedEmail(cacheDir, id, authored); ok {
			cachedEmails = append(cachedEmails, em)
		}
	}

	if m.fuzzyGlobal && m.savedRawEmails != nil && folder == m.savedCurrentF {
		// "~" has the whole cache on screen: a reload of the folder
		// being searched (the background classification finishing, say)
		// refreshes the rows Esc will put back, not the ones shown, as
		// handleEmailsLoaded already does for a folder fetch. Replacing
		// rawEmails here left the typed filter matching the folder's
		// rows alone, so mail from other folders never appeared.
		m.savedRawEmails = cachedEmails
		return
	}

	prevSelectedID := m.selectedID
	prevFolder := m.currentF

	wasListed := m.listsMessage(m.openID)
	defer func() { m.noteOpenAfterReload(wasListed && prevFolder == folder) }()
	m.rawEmails = cachedEmails
	if prevFolder != folder {
		m.resetDetachedState()
	}
	m.rebuildVisibleEmails()

	if prevFolder == folder && prevSelectedID != "" {
		found := false
		for i, e := range m.emails {
			if e.ID == prevSelectedID {
				m.eIdx = i
				m.selectedID = prevSelectedID
				found = true
				break
			}
		}
		if !found {
			if len(m.emails) > 0 {
				m.eIdx = min(m.eIdx, len(m.emails)-1)
				m.selectedID = m.emails[m.eIdx].ID
			} else {
				m.eIdx = 0
				m.selectedID = ""
			}
		}
	} else {
		m.folderJustChanged = true
		if len(m.emails) > 0 {
			m.eIdx = m.openingIndex()
			m.selectedID = m.emails[m.eIdx].ID
		} else {
			m.eIdx = 0
			m.selectedID = ""
		}
	}
	m.adjustScrollOffset()
}

// loadCachedEmail reads one message from the account cache and overlays the
// session's read/replied state and the stored spam classification. authored
// marks the folder it was read from as one the owner wrote, which the row
// renderer shows as a recipient. ok is false when the message is absent or
// unparseable.
func (m *tuiModel) loadCachedEmail(cacheDir cachedir.Account, id email.ID, authored bool) (email.Email, bool) {
	data, err := msg.Read(cacheDir, id)
	if err != nil {
		return email.Email{}, false
	}
	em := email.ParseReader(bytes.NewReader(data), id, "")
	if em == nil {
		return email.Email{}, false
	}
	em.IsAuthored = authored
	em.IsRead = m.isRead[id]
	em.IsReplied = m.isReplied[id]
	if info, err := msg.GetInfo(cacheDir, id); err == nil {
		em.IsSpam = info.IsSpam()
		em.IsPolitical = info.IsPolitical()
		em.IsBlacklisted = info.IsBlacklisted()
		em.Flagged = info.Flagged
	}
	return *em, true
}

func (m *tuiModel) removeEmailByID(id email.ID) {
	m.removeEmailsByID([]email.ID{id})
}

func (m *tuiModel) removeEmailsByID(ids []email.ID) {
	if len(ids) == 0 {
		return
	}
	drop := make(map[email.ID]bool, len(ids))
	for _, id := range ids {
		drop[m.scopedSelection(id)] = true
	}
	m.rawEmails = withoutEmails(m.rawEmails, drop)
	if m.savedRawEmails != nil {
		// Under "~" the folder rows wait here; a removed message must not return with them.
		m.savedRawEmails = withoutEmails(m.savedRawEmails, drop)
	}
	m.rebuildVisibleEmails()
	if len(m.emails) > 0 {
		m.eIdx = min(m.eIdx, len(m.emails)-1)
		m.selectedID = m.emails[m.eIdx].ID
	} else {
		m.eIdx = 0
		m.selectedID = ""
	}
	m.adjustScrollOffset()
}

// withoutEmails returns rows excluding any message in drop.
func withoutEmails(rows []email.Email, drop map[email.ID]bool) []email.Email {
	kept := make([]email.Email, 0, len(rows))
	for _, e := range rows {
		if !drop[e.ID] && !drop[scopedID(e.Account, e.ID)] {
			kept = append(kept, e)
		}
	}
	return kept
}

func (m *tuiModel) cleanupIsReadMap() {
	if len(m.isRead) > 10000 {
		slog.Info("Cleaning up isRead map", slog.Int("currentSize", len(m.isRead)))
		ids := make(map[email.ID]bool)
		for _, e := range m.rawEmails {
			ids[e.ID] = true
		}
		for id := range m.isRead {
			if !ids[id] {
				delete(m.isRead, id)
			}
		}
		slog.Info("Cleaned up isRead map", slog.Int("newSize", len(m.isRead)))
	}
}

func (m *tuiModel) loadAllCachedEmails() {
	if m.client == nil || m.client.Config() == nil {
		return
	}
	cacheDir := m.client.Config().AccountCache
	if !folderindex.HasStructure(cacheDir) {
		return
	}

	var allEmails []email.Email
	if len(m.folders) == 0 {
		return
	}

	for _, f := range m.folders {
		ids, err := folderindex.IDs(cacheDir, f.FullName)
		if err != nil {
			continue
		}
		authored := organize.IsAuthoredFolder(m.client, label.FromServer(f.FullName))
		for _, id := range ids {
			if em, ok := m.loadCachedEmail(cacheDir, id, authored); ok {
				allEmails = append(allEmails, em)
			}
		}
	}

	sortEmailsByDateThenID(allEmails)

	m.savedRawEmails = m.rawEmails
	m.savedCurrentF = m.currentF
	m.savedExpandedThreads = m.expandedThreads
	m.expandedThreads = make(map[threadKey]bool)
	m.rawEmails = allEmails
}
