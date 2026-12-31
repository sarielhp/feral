package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// ruleFormFixture is a TUI over a mock account "Home" whose config.json and
// accounts/Home/rules.json live in a temp config directory, so a save can be
// read back through the loader -- the single writer's output -- rather than
// trusted from the model. INBOX holds the three messages the tests match on.
type ruleFormFixture struct {
	m       *tuiModel
	mock    *mailclient.MockMailClient
	acct    cachedir.Account
	cfgDir  string
	cfgPath string
}

func ruleFormModel(t *testing.T) *ruleFormFixture {
	t.Helper()
	cfg_g.ForbidConfigWrites(false)
	t.Cleanup(func() { cfg_g.ForbidConfigWrites(false) })
	cfgDir := t.TempDir()
	cacheDir := t.TempDir()
	acct := cachedir.At(cacheDir)
	cfgPath := filepath.Join(cfgDir, "config.json")
	seed := []byte(`{"accounts":[{"name":"Home","type":"gmail","username":"home@home.example"}]}`)
	if err := os.WriteFile(cfgPath, seed, 0o600); err != nil {
		t.Fatal(err)
	}
	type row struct {
		id, from, subject string
	}
	rows := []row{
		{"r1", "Alice <alice@lists.example>", "Invoice 42 from Alice"},
		{"r2", "Alice <alice@lists.example>", "Invoice 43 from Alice"},
		{"r3", "Bob <bob@other.example>", "Invoice 44 from Alice"},
	}
	raws := map[email.ID][]byte{}
	var ids []email.ID
	for i, r := range rows {
		date := time.Date(2026, 1, 1+i, 9, 0, 0, 0, time.UTC).Format(time.RFC1123Z)
		raws[email.ID(r.id)] = []byte(fmt.Sprintf("Message-ID: <%s@rule.example>\r\nDate: %s\r\nFrom: %s\r\nSubject: %s\r\n\r\nBody.\r\n", r.id, date, r.from, r.subject))
		if err := msg.Store(acct, email.ID(r.id), raws[email.ID(r.id)], time.Now()); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, email.ID(r.id))
	}
	if err := folderindex.ReplaceAll(acct, "INBOX", ids); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{
		SelectedAccount: "Home",
		Accounts:        []cfg_acc.AccountConfig{{Name: "Home", Type: "gmail", Username: "home@home.example"}},
		Paths:           cfg_g.Paths{CacheRoot: cacheDir, ConfigDir: cfgDir},
		AccountCache:    acct,
	}
	mock := &mailclient.MockMailClient{Cfg: cfg, RawMessages: raws, InboxFolderVal: "INBOX", BackendTypeVal: "gmail",
		Labels:        []string{"INBOX", "Archive", "Projects", "Trash"},
		LabelItems:    []cfg_acc.Item{{Name: "INBOX", FullName: "INBOX", IsLabel: true}, {Name: "Archive", FullName: "Archive", IsLabel: true}, {Name: "Projects", FullName: "Projects", IsLabel: true}},
		DownloadedIDs: map[string][]email.ID{"INBOX": ids},
	}
	client := mailclient.NewCheckingMailClient(mock, "Home", nil)
	bk := &Backend{Folders: stubFolders{ArchiveFn: fixedFolder("Archive"), TrashFn: fixedFolder("Trash"), SpamFn: fixedFolder("Spam")}}
	m := newTuiModel(client, "INBOX", bk)
	m.cfg = cfg
	m.width, m.height = 100, 30
	m.mode = modeIndex
	m.currentF = "INBOX"
	m.loadCachedEmailsForFolder("INBOX")
	// The tree the picker opens lists the account's folders.
	m.folders = mock.LabelItems
	m.globalFolders = mock.LabelItems
	m.globalTree = label.BuildLabelTree(mock.LabelItems)
	m.tree = m.globalTree
	m.buildEntries()
	for i, e := range m.emails {
		if e.ID == "r1" {
			m.eIdx, m.selectedID = i, e.ID
		}
	}
	return &ruleFormFixture{m: m, mock: mock, acct: acct, cfgDir: cfgDir, cfgPath: cfgPath}
}

func (f *ruleFormFixture) rules(t *testing.T) []cfg_acc.Rule {
	t.Helper()
	fc, err := cfg_g.LoadConfigFile(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, acc := range *fc.Accounts {
		if acc.Name == "Home" {
			return acc.Rules
		}
	}
	t.Fatal("account Home not in the saved config")
	return nil
}

// pressRule sends one key through Update and returns the command it made.
func pressRule(t *testing.T, m *tuiModel, k tea.KeyMsg) tea.Cmd {
	t.Helper()
	_, cmd := m.Update(k)
	return cmd
}

// settleRule runs cmd and the messages it produces back through Update, as
// the program does, leaving a still-running command (a tick) behind.
func settleRule(t *testing.T, m *tuiModel, cmd tea.Cmd) {
	t.Helper()
	drain(t, m, cmd)
}

// openRuleForm presses K and settles the archive-folder load, so the form is
// ready to save.
func openRuleForm(t *testing.T, f *ruleFormFixture) {
	t.Helper()
	cmd := pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("K")})
	settleRule(t, f.m, cmd)
	if f.m.ruleForm == nil || f.m.keyScreen() != scrRuleForm {
		t.Fatalf("K did not open the rule form (screen %s, form %v)", f.m.keyScreen(), f.m.ruleForm != nil)
	}
	if f.m.ruleForm.deferLoad {
		t.Fatal("the archive-folder load did not settle")
	}
}

// pressKeys sends runes one at a time.
func pressKeys(t *testing.T, m *tuiModel, keys string) {
	t.Helper()
	for _, r := range keys {
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

// A sender match pre-fills the sender address, saves through the single
// writer, and the apply prompt files both of Alice's messages -- recorded
// for undo from the done message.
func TestRuleFromMessageSenderSaveAndApply(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m

	openRuleForm(t, f)
	form := m.ruleForm
	if form.kind != ruleMatchSender || form.text != "alice@lists.example" {
		t.Fatalf("prefill = kind %v text %q, want sender alice@lists.example", form.kind, form.text)
	}
	if form.action != ruleActionFolder || form.folder != "" {
		t.Fatalf("prefill action %v folder %q, want file into an empty folder", form.action, form.folder)
	}
	// Type the folder: Tab (match) -> Tab (text) -> Tab (action) -> Tab (folder).
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if form.field != ruleFieldFolder {
		t.Fatalf("field = %d, want the folder field", form.field)
	}
	pressKeys(t, m, "Projects")
	// Enter saves through the single writer and leaves the apply prompt open.
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !form.applyPrompt || m.ruleForm != form {
		t.Fatal("Enter did not save into the apply prompt")
	}
	if form.refuseApply != "" {
		t.Fatalf("apply refused: %q", form.refuseApply)
	}
	rules := f.rules(t)
	if len(rules) != 1 || rules[0].Sender != "alice@lists.example" || rules[0].Label != "Projects" {
		t.Fatalf("saved rules = %+v, want alice@lists.example -> Projects", rules)
	}
	if !strings.Contains(m.saveStatus, "Added rule for alice@lists.example -> Projects") {
		t.Fatalf("status = %q", m.saveStatus)
	}
	// y applies: both of Alice's messages move, Bob's stays, and the move is
	// on the undo stack.
	cmd := pressRule(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	settleRule(t, m, cmd)
	if len(f.mock.MovedEmails) != 1 || len(f.mock.MovedEmails[0].MessageIDs) != 2 {
		t.Fatalf("moves = %+v, want one move of r1,r2", f.mock.MovedEmails)
	}
	if f.mock.MovedEmails[0].DestLabel != "Projects" || f.mock.MovedEmails[0].SourceLabel != "INBOX" {
		t.Fatalf("move = %+v, want INBOX -> Projects", f.mock.MovedEmails[0])
	}
	if m.ruleForm != nil {
		t.Fatal("the form stayed open after applying")
	}
	if len(m.undoStack) != 1 || m.undoStack[0].title() != "Filed by rule 2" {
		t.Fatalf("undo stack = %+v, want one 'Filed by rule 2'", m.undoStack)
	}
	if len(m.emails) != 1 || m.emails[0].ID != "r3" {
		t.Fatalf("rows left = %v, want only Bob's r3", m.emails)
	}
	// z undoes it, from the done message's batches.
	cmd = pressRule(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("z")})
	settleRule(t, m, cmd)
	found := false
	for _, mv := range f.mock.MovedEmails {
		if mv.SourceLabel == "Projects" && mv.DestLabel == "INBOX" {
			found = true
		}
	}
	if !found {
		t.Fatalf("z did not move the filed messages back: %+v", f.mock.MovedEmails)
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems: %v", problems)
	}
}

// archive needs no folder name: it files into the account's resolved archive
// folder, and the folder field is skipped while it is the action.
func TestRuleFromMessageArchiveFilesIntoArchiveFolder(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m
	openRuleForm(t, f)
	form := m.ruleForm
	if form.archiveFolder != "Archive" {
		t.Fatalf("archive folder = %q, want Archive", form.archiveFolder)
	}
	// To the action field, then down to archive.
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyDown})
	if form.action != ruleActionArchive {
		t.Fatalf("action = %v, want archive", form.action)
	}
	// Tab from the action wraps to the match, never to a folder field.
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	if form.field != ruleFieldMatch {
		t.Fatalf("field = %d, want match (folder skipped for archive)", form.field)
	}
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !form.applyPrompt {
		t.Fatalf("Enter did not save (err %q)", form.err)
	}
	rules := f.rules(t)
	if len(rules) != 1 || rules[0].Label != "Archive" || rules[0].Sender != "alice@lists.example" {
		t.Fatalf("saved rules = %+v, want alice -> Archive", rules)
	}
	cmd := pressRule(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	settleRule(t, m, cmd)
	if len(f.mock.MovedEmails) == 0 || f.mock.MovedEmails[0].DestLabel != "Archive" {
		t.Fatalf("moves = %+v, want a file into Archive", f.mock.MovedEmails)
	}
}

// The folder picker may open before the account's archive folder is known: the
// answer lands behind it and leaves both the tree and the pick alone.
func TestRuleFolderPickerOpensBeforeTheArchiveAnswer(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m
	answer := pressRule(t, m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("K")})
	form := m.ruleForm
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	if !form.deferLoad || !m.ruleFolderPicking {
		t.Fatalf("loading %v, picking %v; want the picker open before the answer", form.deferLoad, m.ruleFolderPicking)
	}
	settleRule(t, m, answer)
	if form.archiveFolder != "Archive" || m.keyScreen() != scrRuleFolderPick || form.folder != "" {
		t.Fatalf("after the answer: archive %q, screen %s, folder %q", form.archiveFolder, m.keyScreen(), form.folder)
	}
	for i := 0; i < 5 && m.entries[m.cursor].Node.FullName != "Projects"; i++ {
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyDown})
	}
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if form.folder != "Projects" || m.keyScreen() != scrRuleForm {
		t.Errorf("picked %q on screen %s, want Projects on the form", form.folder, m.keyScreen())
	}
}

// With no sender to match on, the subject is pre-filled -- the whole
// subject, editable down to a prefix -- and switching the match kind from
// the sender keeps the typed subject.
func TestRuleFromMessageSubjectPrefillAndEdit(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m
	// r3 has a sender too, so force the subject: open, switch to subject,
	// and the field takes the subject. Then shorten it to a prefix.
	openRuleForm(t, f)
	form := m.ruleForm
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyUp}) // sender -> subject
	if form.kind != ruleMatchSubject {
		t.Fatalf("kind = %v, want subject", form.kind)
	}
	if form.text != "Invoice 42 from Alice" {
		t.Fatalf("subject prefill = %q, want the whole subject", form.text)
	}
	// Edit: Tab to the text, clear it, type a prefix.
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	for range "Invoice 42 from Alice" {
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyBackspace})
	}
	pressKeys(t, m, "Invoice")
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab}) // action
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab}) // folder
	pressKeys(t, m, "Projects")
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if !form.applyPrompt {
		t.Fatalf("Enter did not save (err %q)", form.err)
	}
	rules := f.rules(t)
	if len(rules) != 1 || rules[0].Subject != "Invoice" || rules[0].Sender != "" || rules[0].Label != "Projects" {
		t.Fatalf("saved rules = %+v, want subject Invoice -> Projects", rules)
	}
}

// The folder can be picked from the tree the move prompt uses, and Esc
// there returns to the form with nothing picked.
func TestRuleFromMessageFolderPicker(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m
	openRuleForm(t, f)
	form := m.ruleForm
	// To the folder field, then Ctrl+G opens the picker.
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
	ctrlG := tea.KeyMsg{Type: tea.KeyCtrlG}
	_, _ = m.Update(ctrlG)
	if !m.ruleFolderPicking || m.keyScreen() != scrRuleFolderPick {
		t.Fatalf("Ctrl+G did not open the picker (screen %s)", m.keyScreen())
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems in the picker: %v", problems)
	}
	// Esc returns to the form with no folder picked.
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.ruleFolderPicking || m.keyScreen() != scrRuleForm || form.folder != "" {
		t.Fatalf("Esc in the picker: picking %v, screen %s, folder %q", m.ruleFolderPicking, m.keyScreen(), form.folder)
	}
	// Reopen and pick Projects with Enter.
	_, _ = m.Update(ctrlG)
	if !m.ruleFolderPicking {
		t.Fatal("the picker did not reopen")
	}
	// Walk to Projects in the tree.
	for i := 0; i < 5 && len(m.entries) > 0 && m.entries[m.cursor].Node.FullName != "Projects"; i++ {
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyDown})
	}
	if m.entries[m.cursor].Node.FullName != "Projects" {
		t.Fatalf("tree cursor on %q, want Projects", m.entries[m.cursor].Node.FullName)
	}
	pressRule(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.ruleFolderPicking || form.folder != "Projects" {
		t.Fatalf("pick: picking %v, folder %q, want Projects back on the form", m.ruleFolderPicking, form.folder)
	}
	if m.keyScreen() != scrRuleForm {
		t.Fatalf("screen = %s, want the form", m.keyScreen())
	}
}

// Under --dry-run K refuses before opening: saving would write config.json.
func TestRuleFromMessageDryRunRefuses(t *testing.T) {
	f := ruleFormModel(t)
	f.m.cfg.DryRun = true
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("K")})
	if f.m.ruleForm != nil {
		t.Fatal("K opened the form under --dry-run")
	}
	if !f.m.showError || f.m.err == nil || !strings.Contains(f.m.err.Error(), "dry-run") {
		t.Fatalf("error = %v, want a dry-run refusal", f.m.err)
	}
	if rules := f.rules(t); len(rules) != 0 {
		t.Fatalf("rules saved under --dry-run: %+v", rules)
	}
}

// Under --read-only the rule may be saved (a local setting), but applying it
// now is refused and nothing moves.
func TestRuleFromMessageReadOnlySavesButRefusesApply(t *testing.T) {
	f := ruleFormModel(t)
	f.m.cfg.ReadOnly = true
	openRuleForm(t, f)
	form := f.m.ruleForm
	if form == nil {
		t.Fatal("K did not open under --read-only")
	}
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyTab})
	pressKeys(t, f.m, "Projects")
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyEnter})
	if !form.applyPrompt {
		t.Fatalf("Enter did not save under --read-only (err %q)", form.err)
	}
	if form.refuseApply == "" || !form.refuseReadOnly {
		t.Fatalf("apply refusal = %q (readOnly %v), want a read-only refusal", form.refuseApply, form.refuseReadOnly)
	}
	// The dialog does not ask: it shows only that the rule was saved and
	// not applied -- no "Apply to … now?" beside the refusal.
	view := ansi.Strip(f.m.View())
	if !strings.Contains(view, "Rule saved; not applied (read-only)") {
		t.Errorf("read-only dialog lacks the saved-not-applied line:\n%s", view)
	}
	if strings.Contains(view, "Apply to") || strings.Contains(view, "apply refused") {
		t.Errorf("read-only dialog still asks and refuses:\n%s", view)
	}
	if rules := f.rules(t); len(rules) != 1 || rules[0].Label != "Projects" {
		t.Fatalf("rules = %+v, want the saved Projects rule", rules)
	}
	// y reports the refusal and moves nothing.
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if f.m.ruleForm != nil {
		t.Fatal("the form stayed open after a refused apply")
	}
	if len(f.mock.MovedEmails) != 0 {
		t.Fatalf("moves under --read-only: %+v", f.mock.MovedEmails)
	}
	if f.m.saveStatus != "Rule saved; not applied (read-only)" {
		t.Fatalf("status = %q, want the saved-not-applied line", f.m.saveStatus)
	}
}

// A read-only account (its own read_only) is the same: the rule saves, the
// apply is refused. The client's config says so through the decorator's
// mirror, so this also covers the imap-shaped account.
func TestRuleFromMessageReadOnlyAccountRefusesApply(t *testing.T) {
	f := ruleFormModel(t)
	f.mock.Cfg.ReadOnly = true
	f.m.cfg.Accounts[0].ReadOnly = true
	openRuleForm(t, f)
	form := f.m.ruleForm
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyTab})
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyTab})
	pressKeys(t, f.m, "Projects")
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyEnter})
	if !form.applyPrompt || form.refuseApply == "" {
		t.Fatalf("applyPrompt %v, refuseApply %q; want a refused apply", form.applyPrompt, form.refuseApply)
	}
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if len(f.mock.MovedEmails) != 0 {
		t.Fatalf("moves on a read-only account: %+v", f.mock.MovedEmails)
	}
	if len(f.rules(t)) != 1 {
		t.Fatal("the rule was not saved for a read-only account")
	}
}

// Esc cancels at any point and saves nothing.
func TestRuleFromMessageEscCancels(t *testing.T) {
	f := ruleFormModel(t)
	openRuleForm(t, f)
	pressRule(t, f.m, tea.KeyMsg{Type: tea.KeyEsc})
	if f.m.ruleForm != nil || f.m.ruleFolderPicking {
		t.Fatal("Esc left the form open")
	}
	if rules := f.rules(t); len(rules) != 0 {
		t.Fatalf("Esc saved rules: %+v", rules)
	}
	if problems := f.m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems after Esc: %v", problems)
	}
}

// On a 40x15 screen a long archive-folder note must not push the form's
// fields out of the cropped dialog.
func TestRuleForm_NoteKeepsFieldsVisibleAt40x15(t *testing.T) {
	f := ruleFormModel(t)
	m := f.m
	m.width, m.height = 40, 15
	openRuleForm(t, f)
	form := m.ruleForm
	form.action = ruleActionFolder
	form.err = `archive folder: archive target folder not found on server (neither 'Archive' nor 'Received' exists)`
	view := ansi.Strip(m.View())
	for _, label := range []string{"Match on:", "Action:", "Folder:"} {
		if !strings.Contains(view, label) {
			t.Errorf("40x15 rule form lost field label %q:\n%s", label, view)
		}
	}
	if !strings.Contains(view, "…") {
		t.Errorf("40x15 rule form did not mark the capped note with an ellipsis:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		if w := ansi.StringWidth(line); w > m.width {
			t.Errorf("line is %d cells at width %d: %q", w, m.width, line)
		}
	}
}

// The form, its apply prompt and the picker fit the pane at every width the
// screen tests draw, with a long sender and subject in them.
func TestRuleFormWidths(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		f := ruleFormModel(t)
		m := f.m
		m.emails[0].FromRaw = "A Very Long Sender Name <a.very.long.sender.address@averylongdomain.example.org>"
		m.emails[0].FromEmail = "a.very.long.sender.address@averylongdomain.example.org"
		m.emails[0].Subject = "A very long subject line that keeps going and going and going with more words"
		m.width, m.height = width, 30
		openRuleForm(t, f)
		for name, view := range map[string]string{"form": m.View(), "render": renderRuleForm(m)} {
			for _, line := range strings.Split(view, "\n") {
				if w := ansi.StringWidth(line); w > width {
					t.Errorf("width %d: a %s line is %d cells wide: %q", width, name, w, line)
				}
			}
		}
		// The picker fits too.
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyTab})
		_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
		for _, line := range strings.Split(m.View(), "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("width %d: a picker line is %d cells wide: %q", width, w, line)
			}
		}
		if problems := m.stateProblems(); len(problems) != 0 {
			t.Errorf("width %d: state problems: %v", width, problems)
		}
	}
}

// Long text wraps by words to the dialog width instead of being cut: the
// warning's tail and the footer's "[Enter] save" survive whole at every
// width, and a label stays on the same line as a value that fits it.
func TestRuleForm_WrapsLongLinesWithoutCutting(t *testing.T) {
	for _, width := range []int{60, 80, 120} {
		f := ruleFormModel(t)
		m := f.m
		m.emails[0].FromEmail = "a.very.long.sender.address@averylongdomain.example.org"
		m.emails[0].Subject = "A very long subject line that keeps going and going and going with more distinctive tail words"
		m.width, m.height = width, 40
		openRuleForm(t, f)
		form := m.ruleForm
		pressRule(t, m, tea.KeyMsg{Type: tea.KeyUp}) // sender -> subject, the long text
		if form.kind != ruleMatchSubject {
			t.Fatalf("width %d: kind = %v, want subject", width, form.kind)
		}
		form.err = "archive folder: archive target folder not found on server (neither Archive nor All Mail exists here)"
		view := ansi.Strip(m.View())
		for _, line := range strings.Split(view, "\n") {
			if w := ansi.StringWidth(line); w > width {
				t.Errorf("width %d: a line is %d cells wide: %q", width, w, line)
			}
		}
		for _, want := range []string{"[Enter] save", "here)", "tail words"} {
			if !strings.Contains(view, want) {
				t.Errorf("width %d: wrapped dialog lost %q:\n%s", width, want, view)
			}
		}
		for _, cut := range []string{"(neit…", "[Enter] s…"} {
			if strings.Contains(view, cut) {
				t.Errorf("width %d: dialog was cut at %q:\n%s", width, cut, view)
			}
		}
		labelLine := ""
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, "Match on:") {
				labelLine = line
			}
		}
		if !strings.Contains(labelLine, "subject") {
			t.Errorf("width %d: label and value split apart: %q", width, labelLine)
		}
	}
}
