package tui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// K (make a rule from this message) opens a small form pre-filled from the
// message under the cursor: match by sender, by subject, or -- when the
// message came through a mailing list -- by its List-Id, which is then the
// default kind; file into a folder or archive. Saving goes through
// cfg_g.UpsertRule -- the path `feral rule add` uses, ending in
// cfg_g.SaveConfigFile, the one writer of rules.json -- never a direct file
// write. After saving the form offers to apply the rule to the current
// folder now, as a normal undo-recorded move.
//
// One offer the planned feature named is still left out because the rule
// shape cannot carry it: a mark-read action (a rule's only action is its
// label, a filing). The subject match is MatchRules' prefix match, not a
// contains: the form's pre-fill is the whole subject, so a new message
// repeats it exactly, and the user can shorten it to a prefix -- never
// lengthen it into a contains.

// ruleMatchKind is which criterion the form's second field fills.
type ruleMatchKind int

const (
	ruleMatchSender ruleMatchKind = iota
	ruleMatchSubject
	ruleMatchList
)

// ruleFolderAction is what a matched message gets: filed into a folder, or
// archived (filed into the account's archive folder, CheckAndApplyRules'
// label for it). Both are cfg_acc.Rule{Label: ...}, the only action the
// shape has; archive needs no folder name of its own.
type ruleFolderAction int

const (
	ruleActionFolder ruleFolderAction = iota
	ruleActionArchive
)

const (
	// ruleFieldMatch is the Tab/Shift+Tab order: match kind, its text, action,
	// then (file only) the folder.
	ruleFieldMatch = iota
	ruleFieldText
	ruleFieldAction
	ruleFieldFolder
	ruleFieldCount
)

// ruleFormState is what K captured when the prompt opened: the message, the
// plan that says which account and folder it is in, and the fields being
// edited. The list can change under an open form, so nothing is read again
// from the model at Enter. archiveFolder is the account's archive folder,
// resolved in the background at open; it is "" until that answer lands, and
// until then the archive action cannot be chosen or applied.
type ruleFormState struct {
	id            email.ID
	plan          actionPlan
	account       string // the message's own account, for the apply
	kind          ruleMatchKind
	text          string // the sender address, the subject, or the List-Id (editable)
	action        ruleFolderAction
	folder        string // the folder typed, or picked from the tree
	field         int    // which field has the keys
	archiveFolder string
	deferLoad     bool // true until the archive answer has landed
	err           string
	// applyPrompt is set once the rule is saved: the form now asks whether to
	// apply it to the current folder now, and refuseApply says why that is
	// refused when it is. A read-only refusal (refuseReadOnly) is not asked
	// at all: the form only reports the saved, unapplied rule.
	applyPrompt    bool
	refuseApply    string
	refuseReadOnly bool
	savedLabel     string
	savedFolder    string // currentF at open: the folder the apply runs over
	sourceIsInbox  bool   // currentF at open is the inbox: archiving out of it is not a no-op in every backend
}

// ruleLoadDoneMsg reports the archive-folder resolution begun at open.
type ruleLoadDoneMsg struct {
	form   *ruleFormState
	folder string
	err    error
}

// ruleApplyDoneMsg reports the apply-now run: what the server accepted, as
// batches, and every failure.
type ruleApplyDoneMsg struct {
	moved []email.ID
	dest  string
	undo  []undoBatch
	err   error
}

// beginRuleFromMessage opens the form for the current message. Refusals that
// would make the whole form useless come first: --dry-run (saving writes
// config.json, which SaveConfigFile refuses), a message with no sender,
// subject or List-Id to match on, and an account the rule cannot be saved
// for. A --read-only session or a read-only account may save -- a local
// setting,
// like `account display-name` -- but applying now is refused.
func (m *tuiModel) beginRuleFromMessage() (tea.Model, tea.Cmd) {
	if m.isDryRun() {
		m.err = errors.New("--dry-run: would save a rule to the configuration; nothing saved")
		m.showError = true
		return m, nil
	}
	id := m.currentEmailID()
	if id == "" {
		return m, nil
	}
	em := m.findEmailByID(id)
	if em == nil {
		return m, nil
	}
	_, sender := m.resolveCurrentSender(id)
	subject := strings.TrimSpace(em.Subject)
	listID := strings.TrimSpace(em.ListID)
	if sender == "" && subject == "" && listID == "" {
		m.err = errors.New("make a rule: this message has no sender address, subject or List-Id to match on")
		m.showError = true
		return m, nil
	}
	account := m.ruleOwnerAccount(id)
	if account == "" {
		m.err = errors.New("make a rule: this message has no known account to save the rule for")
		m.showError = true
		return m, nil
	}
	text := sender
	kind := ruleMatchSender
	if text == "" {
		text, kind = subject, ruleMatchSubject
	}
	if listID != "" {
		// A message from a mailing list defaults to matching on the list:
		// that is the criterion that files everything from it alike.
		text, kind = listID, ruleMatchList
	}
	form := &ruleFormState{
		id: id, plan: m.planAction([]email.ID{id}, m.currentF), account: account,
		kind: kind, text: text,
		folder:      m.ruleDefaultFolder(em),
		deferLoad:   true,
		savedFolder: m.currentF, sourceIsInbox: m.currentFIsInbox(),
	}
	m.ruleForm = form
	return m, m.ruleArchiveLoad(form)
}

// ruleOwnerAccount is the account the message belongs to, for the rule's
// account: the message's own in a unified inbox, else the active account.
func (m *tuiModel) ruleOwnerAccount(id email.ID) string {
	if em := m.findEmailByID(id); em != nil && em.Account != "" {
		return em.Account
	}
	if c := m.Config(); c != nil && c.SelectedAccount != "" {
		return string(c.SelectedAccount)
	}
	accounts := m.getAccounts()
	if idx := m.currentAccountIndex(); idx >= 0 && idx < len(accounts) {
		return accounts[idx].Name
	}
	return ""
}

// ruleDefaultFolder pre-fills the folder field with the folder the message
// already sits in, when that is not the inbox: the answer to "file mail like
// this where this one went".
func (m *tuiModel) ruleDefaultFolder(em *email.Email) string {
	if em == nil || m.currentF == "" || m.currentFIsInbox() {
		return ""
	}
	// A pseudo-view is not a folder the message sits in: a search, a
	// saved set or the unified inbox, whose internal name saved
	// unedited would file the rule into a bogus label.
	if isSearchView(m.currentF) || isVirtualView(m.currentF) || isUnifiedInbox(m.currentF) ||
		strings.HasPrefix(strings.ToLower(m.currentF), "%all:") {
		return ""
	}
	return m.currentF
}

// currentFIsInbox reports whether the folder on screen is the inbox of the
// active account: its InboxFolder() when the client names one, else a
// case-insensitive "inbox".
func (m *tuiModel) currentFIsInbox() bool {
	if m.client == nil {
		return strings.EqualFold(m.currentF, "inbox")
	}
	return strings.EqualFold(m.currentF, m.client.InboxFolder().String())
}

// ruleArchiveLoad resolves the account's archive folder in the background.
// Off the Update goroutine; the answer lands as ruleLoadDoneMsg.
func (m *tuiModel) ruleArchiveLoad(form *ruleFormState) tea.Cmd {
	client, err := m.targetClient(form.plan, form.id)
	if err != nil {
		return func() tea.Msg { return ruleLoadDoneMsg{form: form, err: err} }
	}
	return func() tea.Msg {
		folder, err := m.bk.folders().ResolveArchiveTarget(client)
		return ruleLoadDoneMsg{form: form, folder: folder.String(), err: err}
	}
}

// handleRuleMsg takes the form's two messages: the deferred archive answer
// and the apply-now report.
func (m *tuiModel) handleRuleMsg(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case ruleLoadDoneMsg:
		return m.handleRuleLoadDone(msg)
	case ruleApplyDoneMsg:
		return m.handleRuleApplyDone(msg)
	}
	return m, nil
}

// handleRuleLoadDone takes the deferred archive answer: while the same form
// is still open it fills the archive action's folder, and a failure is
// reported in the form rather than as a banner over a save. An answer for a
// form that has closed is dropped.
func (m *tuiModel) handleRuleLoadDone(msg ruleLoadDoneMsg) (tea.Model, tea.Cmd) {
	if m.ruleForm != msg.form {
		return m, nil
	}
	msg.form.deferLoad = false
	if msg.err != nil {
		msg.form.err = "archive folder: " + msg.err.Error()
		return m, nil
	}
	msg.form.archiveFolder = msg.folder
	return m, nil
}

// kRuleForm takes the keys while the form (or its apply prompt) is open.
// Esc/q cancel at any point; everything else is the form's own.
func (m *tuiModel) kRuleForm(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	form := m.ruleForm
	if form == nil {
		return m, nil
	}
	s := k.String()
	if form.applyPrompt {
		return m.kRuleApplyPrompt(k)
	}
	switch {
	case k.Type == tea.KeyEsc || s == "esc" || s == "q":
		m.closeRuleForm()
	case k.Type == tea.KeyTab || s == "tab":
		m.ruleAdvanceField(1)
	case k.Type == tea.KeyShiftTab || s == "shift+tab":
		m.ruleAdvanceField(-1)
	case k.Type == tea.KeyEnter || s == "enter":
		return m.submitRuleForm()
	case s == "ctrl+g":
		form.field = ruleFieldFolder
		return m.openRuleFolderPicker()
	case k.Type == tea.KeyUp || k.Type == tea.KeyDown || s == "up" || s == "down":
		m.ruleCycleField()
	default:
		m.ruleEditField(k)
	}
	return m, nil
}

// kRuleApplyPrompt answers the shared "Apply to <folder> now?" question: y
// runs the rule over the saved folder through the plan's client, as a normal
// undo-recorded move; n/N/Esc/Enter leaves it saved and unapplied; any other
// key leaves the question open. A read-only refusal was never asked: the
// form shows only the saved, unapplied rule, and any key closes it. Another
// refusal (a locked folder, say) closes with the reason in the status line
// when y presses it anyway.
func (m *tuiModel) kRuleApplyPrompt(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	form := m.ruleForm
	if form == nil {
		return m, nil
	}
	if form.refuseReadOnly {
		m.ruleForm = nil
		m.saveStatus = "Rule saved; not applied (read-only)"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	switch confirmAnswer(k) {
	case confirmKeyYes:
		if form.refuseApply != "" {
			m.ruleForm = nil
			m.saveStatus = form.refuseApply
			m.saveStatusTime = time.Now()
			return m, nil
		}
		return m.executeRuleApply()
	case confirmKeyNo:
		m.ruleForm = nil
		m.saveStatus = "Rule saved; not applied."
		m.saveStatusTime = time.Now()
	}
	return m, nil
}

// closeRuleForm leaves the form as it was: nothing saved, nothing asked.
func (m *tuiModel) closeRuleForm() {
	m.ruleForm = nil
	m.ruleFolderPicking = false
	if m.treeOpen {
		m.closeTree()
	}
}

// ruleAdvanceField moves the focused field, wrapping, and skipping the
// folder field while the action is archive (it has no folder to name).
func (m *tuiModel) ruleAdvanceField(delta int) {
	form := m.ruleForm
	if form == nil {
		return
	}
	form.field = (form.field + delta + ruleFieldCount) % ruleFieldCount
	if form.action == ruleActionArchive {
		if form.field == ruleFieldFolder {
			form.field = (form.field + delta + ruleFieldCount) % ruleFieldCount
		}
	}
}

// ruleCycleField answers the arrow keys on the match and action selectors.
// On a text field they do nothing: the text is typed, not cycled. The match
// selector moves either way through the kinds the message offers -- sender
// and subject always, list when it has a List-Id -- and its text follows the
// kind: the field holds one kind's text at a time, so switching replaces it
// with the other criterion's pre-fill (an empty one when the message has
// none).
func (m *tuiModel) ruleCycleField() {
	form := m.ruleForm
	if form == nil {
		return
	}
	switch form.field {
	case ruleFieldMatch:
		kinds := m.ruleMatchKinds()
		next := kinds[0]
		for i, kind := range kinds {
			if kind == form.kind {
				next = kinds[(i+1)%len(kinds)]
			}
		}
		form.kind = next
		form.text = m.ruleTextForKind(next)
	case ruleFieldAction:
		if form.deferLoad {
			return
		}
		form.action = 1 - form.action
		if form.action == ruleActionArchive && form.field == ruleFieldFolder {
			form.field = ruleFieldAction
		}
	}
}

// ruleMatchKinds are the match kinds the form's message offers, in cycle
// order: sender, subject, and list when the message has a List-Id.
func (m *tuiModel) ruleMatchKinds() []ruleMatchKind {
	kinds := []ruleMatchKind{ruleMatchSender, ruleMatchSubject}
	if em := m.findEmailByID(m.ruleForm.id); em != nil && strings.TrimSpace(em.ListID) != "" {
		kinds = append(kinds, ruleMatchList)
	}
	return kinds
}

// ruleTextForKind re-reads the message the form opened on for the pre-fill
// of the kind switched to.
func (m *tuiModel) ruleTextForKind(kind ruleMatchKind) string {
	switch kind {
	case ruleMatchSubject:
		if em := m.findEmailByID(m.ruleForm.id); em != nil {
			return strings.TrimSpace(em.Subject)
		}
	case ruleMatchList:
		if em := m.findEmailByID(m.ruleForm.id); em != nil {
			return strings.TrimSpace(em.ListID)
		}
	default:
		_, sender := m.resolveCurrentSender(m.ruleForm.id)
		return sender
	}
	return ""
}

// ruleEditField types into the focused text field: the match text, or the
// folder name. The match selector and the action selector take no text.
func (m *tuiModel) ruleEditField(k tea.KeyMsg) {
	form := m.ruleForm
	if form == nil {
		return
	}
	target := ""
	switch form.field {
	case ruleFieldText:
		target = form.text
	case ruleFieldFolder:
		if form.action == ruleActionArchive {
			return
		}
		target = form.folder
	default:
		return
	}
	switch {
	case k.Type == tea.KeyBackspace || k.String() == "backspace" || k.String() == "ctrl+h":
		target = dropLastRune(target)
	case k.Type == tea.KeySpace:
		target += " "
	default:
		if len(k.Runes) > 0 {
			target += string(singleLine(k.Runes))
		}
	}
	form.err = ""
	if form.field == ruleFieldText {
		form.text = target
	} else {
		form.folder = target
	}
}

// openRuleFolderPicker puts the folder tree over the form: the same tree
// `;s` and the save dialog use, opened on the form's account. The form's
// folder field takes the picked name; Esc there returns to the form.
func (m *tuiModel) openRuleFolderPicker() (tea.Model, tea.Cmd) {
	m.ruleFolderPicking = true
	m.treeOpen = true
	m.showGlobalTree = true
	m.inFolderSearch = false
	m.folderSearch = ""
	m.buildEntries()
	m.focusFolderEntry(m.currentF)
	return m, nil
}

// kRuleFolderPick takes the keys while the folder tree is over the form. It
// is the tree's own handler, with two keys of its own: Enter/F2 pick the
// folder under the cursor into the form, and Esc/f/q return to the form
// without one. The tree's search (/...) works as it does everywhere.
func (m *tuiModel) kRuleFolderPick(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	form := m.ruleForm
	if form == nil {
		m.ruleFolderPicking = false
		return m, nil
	}
	s := k.String()
	switch {
	case s == "enter" || s == "f2":
		return m.pickRuleFolder()
	case s == "esc" || s == "f" || s == "q":
		if m.inFolderSearch {
			return m.kFolder(k)
		}
		m.ruleFolderPicking = false
		m.closeTree()
		return m, nil
	default:
		return m.kFolder(k)
	}
}

// pickRuleFolder takes the folder under the tree's cursor as the form's
// folder and returns to the form. A unified-inbox or Flagged entry is a
// view, not a folder, and is refused as the bulk move refuses it.
func (m *tuiModel) pickRuleFolder() (tea.Model, tea.Cmd) {
	form := m.ruleForm
	if m.cursor < 0 || m.cursor >= len(m.entries) || m.entries[m.cursor].Node == nil {
		return m, nil
	}
	name := m.entries[m.cursor].Node.FullName
	if isUnifiedInbox(name) || isFlaggedTreeFolder(name) {
		return m, nil
	}
	form.folder = name
	form.err = ""
	m.ruleFolderPicking = false
	m.closeTree()
	return m, nil
}

// criterion is the cfg_g criterion the form's kind saves through.
func (f *ruleFormState) criterion() cfg_g.RuleCriterion {
	switch f.kind {
	case ruleMatchSubject:
		return cfg_g.RuleCriterionSubject
	case ruleMatchList:
		return cfg_g.RuleCriterionList
	default:
		return cfg_g.RuleCriterionSender
	}
}

// ruleRule returns the rule the form would save, and why it cannot yet.
func (f *ruleFormState) buildRule() (cfg_acc.Rule, error) {
	text := strings.TrimSpace(f.text)
	if text == "" {
		switch f.kind {
		case ruleMatchList:
			return cfg_acc.Rule{}, errors.New("make a rule: the List-Id is empty")
		case ruleMatchSubject:
			return cfg_acc.Rule{}, errors.New("make a rule: the subject is empty")
		default:
			return cfg_acc.Rule{}, errors.New("make a rule: the sender address is empty")
		}
	}
	rule := cfg_acc.Rule{Label: f.label()}
	switch f.kind {
	case ruleMatchSender:
		if !email.IsValidEmailOrDomain(text) {
			return cfg_acc.Rule{}, fmt.Errorf("make a rule: %q is not a valid email address or domain pattern", text)
		}
		rule.Sender = text
	case ruleMatchList:
		id := email.ParseListID(text)
		if id == "" {
			return cfg_acc.Rule{}, fmt.Errorf("make a rule: %q is not a List-Id", text)
		}
		rule.List = id
	default:
		rule.Subject = text
	}
	if rule.Label == "" {
		return cfg_acc.Rule{}, errors.New("choose a folder to file into, or archive")
	}
	return rule, nil
}

// label is the folder the matched mail is filed into: the typed or picked
// folder, or the account's archive folder for the archive action.
func (f *ruleFormState) label() string {
	if f.action == ruleActionArchive {
		return f.archiveFolder
	}
	return strings.TrimSpace(f.folder)
}

// submitRuleForm saves the rule through cfg_g.UpsertRule -- resolving the
// message's own account first, so a unified-inbox message saves its rule on
// its own account -- and, on success, turns the form into the apply prompt.
// A validation error stays in the form; a save under --dry-run is refused by
// SaveConfigFile itself and reported the same way.
func (m *tuiModel) submitRuleForm() (tea.Model, tea.Cmd) {
	form := m.ruleForm
	if form == nil {
		return m, nil
	}
	if m.isDryRun() {
		m.err = errors.New("--dry-run: would save a rule to the configuration; nothing saved")
		m.showError = true
		return m, nil
	}
	if form.deferLoad {
		form.err = "still finding the archive folder; enter again in a moment"
		return m, nil
	}
	rule, err := form.buildRule()
	if err != nil {
		form.err = err.Error()
		return m, nil
	}
	// Resolve the message's own account: in a unified inbox each message
	// saves its rule on the account it belongs to, never the active one.
	cfg := m.cfg
	if cfg == nil {
		cfg = m.Config()
	}
	if cfg != nil && form.account != "" {
		if scoped, rerr := cfg_g.SelectAccount(cfg, form.account); rerr == nil {
			cfg = scoped
		}
	}
	if cfg == nil {
		form.err = "make a rule: no configuration to save the rule in"
		return m, nil
	}
	resolved, err := cfg_g.Resolve(cfg)
	if err != nil {
		form.err = err.Error()
		return m, nil
	}
	updated, _, replaced, err := cfg_g.UpsertRule(resolved, rule, form.criterion())
	if err != nil {
		form.err = err.Error()
		return m, nil
	}
	form.applyPrompt = true
	form.savedLabel = rule.Label
	form.refuseApply, form.refuseReadOnly = m.ruleApplyRefusal(form, resolved.Account)
	verb := "Added"
	if updated {
		verb = fmt.Sprintf("Updated (%s -> %s)", replaced, rule.Label)
	}
	m.saveStatus = fmt.Sprintf("%s rule for %s -> %s (Account: %s)", verb, cfg_g.RuleDesc(rule), rule.Label, resolved.Account.Name)
	m.saveStatusTime = time.Now()
	return m, nil
}

// ruleApplyRefusal is why applying the just-saved rule now is refused, or ""
// when it may run: --read-only, an account that refuses changes, a locked
// destination, or a folder with nothing to apply to. The rule itself is
// already saved; this only gates the move. The second result separates a
// read-only session or account -- where asking would only be refused --
// from the other refusals.
func (m *tuiModel) ruleApplyRefusal(form *ruleFormState, acc *cfg_acc.AccountConfig) (string, bool) {
	if m.sessionReadOnly() {
		return "apply refused under --read-only: the rule is saved, nothing was moved", true
	}
	if acc != nil && acc.RefusesChanges() {
		return fmt.Sprintf("apply refused: account %s is read-only; the rule is saved, nothing was moved", acc.Name), true
	}
	if m.accountRefusesChanges(form.account) {
		return fmt.Sprintf("apply refused: account %s is read-only; the rule is saved, nothing was moved", form.account), true
	}
	if client, err := m.targetClient(form.plan, form.id); err == nil && mailclient.Refuses(client) {
		return "apply refused: this account is read-only; the rule is saved, nothing was moved", true
	}
	if form.savedFolder == "" || isSearchView(form.savedFolder) || isVirtualView(form.savedFolder) {
		return fmt.Sprintf("apply refused: %q is not a folder to apply a rule to; the rule is saved", folderDisplayName(form.savedFolder)), false
	}
	if form.action == ruleActionArchive && form.sourceIsInbox && form.archiveFolder == "" {
		return "apply refused: no archive folder could be resolved; the rule is saved", false
	}
	if acc != nil && acc.IsFolderReadOnly(form.savedLabel) {
		return fmt.Sprintf("apply refused: %s is locked read-only; the rule is saved, nothing was moved", form.savedLabel), false
	}
	if m.lockedFolders[strings.ToLower(form.savedLabel)] {
		return fmt.Sprintf("apply refused: folder %q is locked read-only; the rule is saved, nothing was moved", form.savedLabel), false
	}
	return "", false
}

// executeRuleApply runs the saved rule over the folder it was made in,
// through the plan's client, as a normal move: each matching message moves
// to the rule's label, and what the server accepted is recorded for undo
// from the done message, never at the key.
func (m *tuiModel) executeRuleApply() (tea.Model, tea.Cmd) {
	form := m.ruleForm
	if form == nil {
		return m, nil
	}
	client, src, err := m.target(form.plan, form.id)
	if err != nil {
		m.ruleForm = nil
		m.err = fmt.Errorf("applying the rule: %w", err)
		m.showError = true
		return m, nil
	}
	rule := cfg_acc.Rule{Label: form.savedLabel}
	switch form.kind {
	case ruleMatchSender:
		rule.Sender = strings.TrimSpace(form.text)
	case ruleMatchList:
		rule.List = form.text
	default:
		rule.Subject = strings.TrimSpace(form.text)
	}
	ids := m.matchingIDs(client, rule)
	dest := label.FromServer(form.savedLabel)
	m.ruleForm = nil
	m.showLoad = loadApplyingRule
	m.loadEscNoted = false
	return m, func() tea.Msg {
		return m.runRuleApply(client, ids, src, dest)
	}
}

// matchingIDs is the folder's own listing filtered by the rule: the same
// rows the apply moves, judged by the same MatchRules the backends use.
func (m *tuiModel) matchingIDs(client mailclient.MailClient, rule cfg_acc.Rule) []email.ID {
	var ids []email.ID
	for _, em := range m.emails {
		if em.Account != "" && client.Config() != nil && !strings.EqualFold(em.Account, string(client.Config().SelectedAccount)) {
			continue
		}
		if cfg_acc.MatchRules([]cfg_acc.Rule{rule}, cfg_acc.RuleInput{Sender: em.FromEmail, Subject: em.Subject, ListID: em.ListID}) != nil {
			ids = append(ids, em.ID)
		}
	}
	return ids
}

const loadApplyingRule = "Applying rule..."

// runRuleApply moves the matching ids into the rule's folder on its account.
// Off the Update goroutine. A whole-batch failure names every id; a partial
// one names the rest, through mailclient.AcceptedIDs.
func (m *tuiModel) runRuleApply(client mailclient.MailClient, ids []email.ID, src string, dest label.Folder) ruleApplyDoneMsg {
	if len(ids) == 0 {
		return ruleApplyDoneMsg{dest: dest.String()}
	}
	err := client.MoveEmail(ids, label.FromServer(src), dest)
	accepted := mailclient.AcceptedIDs(ids, err)
	var undo []undoBatch
	if len(accepted) > 0 {
		undo = []undoBatch{newUndoBatch(client, dest, label.FromServer(src), accepted)}
	}
	return ruleApplyDoneMsg{moved: accepted, dest: dest.String(), undo: undo, err: err}
}

// handleRuleApplyDone reports the apply: the moved rows leave the list, the
// accepted move is recorded for undo from this done message, and the status
// says how many a refusal left behind.
func (m *tuiModel) handleRuleApplyDone(msg ruleApplyDoneMsg) (tea.Model, tea.Cmd) {
	m.showLoad = ""
	m.loadEscNoted = false
	for _, id := range msg.moved {
		m.removeEmailByID(id)
	}
	m.dropFromSavedSet(msg.moved)
	if msg.err != nil {
		m.err = fmt.Errorf("applying the rule to %s: %w", msg.dest, msg.err)
		m.showError = true
		if len(msg.moved) > 0 {
			m.recordUndo(undoEntry{verb: "Filed by rule", batches: msg.undo})
			return m, m.withFolderRefresh(nil)
		}
		return m, nil
	}
	if len(msg.moved) == 0 {
		m.saveStatus = "Rule applied: nothing in this folder matches it."
		m.saveStatusTime = time.Now()
		return m, nil
	}
	note := m.recordUndo(undoEntry{verb: "Filed by rule", batches: msg.undo})
	m.saveStatus = fmt.Sprintf("Rule applied: filed %d message(s) into %s%s", len(msg.moved), msg.dest, note)
	m.saveStatusTime = time.Now()
	return m, m.withFolderRefresh(nil)
}
