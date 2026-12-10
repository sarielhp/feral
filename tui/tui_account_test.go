package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/tui/render"

	tea "github.com/charmbracelet/bubbletea"
)

func newTestMultiAccountModel(accounts []cfg_acc.AccountConfig, selected string) *tuiModel {
	cfg := &cfg_g.Config{
		Accounts:        accounts,
		SelectedAccount: cfg_g.AccountName(selected),
	}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "", nil)
	m.cfg = cfg
	m.width = 80
	m.height = 24
	m.theme = render.NewThemeManager()
	return m
}

func TestAccountSwitch_GetAccountsAndCurrentIndex(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal Gmail", Type: "gmail", Username: "user1@gmail.com"},
		{Name: "work", DisplayName: "Work Fastmail", Type: "jmap", Username: "user2@fastmail.com"},
	}
	m := newTestMultiAccountModel(accs, "work")

	got := m.getAccounts()
	if len(got) != 2 {
		t.Fatalf("expected 2 accounts, got %d", len(got))
	}

	idx := m.currentAccountIndex()
	if idx != 1 {
		t.Fatalf("expected current account index 1 for 'work', got %d", idx)
	}

	m.Config().SelectedAccount = "personal"
	idx = m.currentAccountIndex()
	if idx != 0 {
		t.Fatalf("expected current account index 0 for 'personal', got %d", idx)
	}
}

func TestAccountSwitch_OpenCloseOverlay(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "acc1", DisplayName: "Account 1", Type: "gmail"},
		{Name: "acc2", DisplayName: "Account 2", Type: "jmap"},
	}
	m := newTestMultiAccountModel(accs, "acc1")

	// Pressing 'a' in index mode should open account overlay
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if !m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen to be true after pressing 'a'")
	}
	if m.accountCursor != 0 {
		t.Errorf("expected accountCursor 0, got %d", m.accountCursor)
	}

	// Pressing 'Esc' should close account overlay
	m.key(tea.KeyMsg{Type: tea.KeyEsc})
	if m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen to be false after pressing Esc")
	}

	// F3 is the one key that opens the picker
	m.key(tea.KeyMsg{Type: tea.KeyF3})
	if !m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen to be true after pressing F3")
	}

	// Pressing 'q' should close overlay
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen to be false after pressing 'q'")
	}
}

func TestAccountSwitch_OverlayNavigationAndSelection(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "acc1", DisplayName: "Account 1", Type: "gmail"},
		{Name: "acc2", DisplayName: "Account 2", Type: "jmap"},
		{Name: "acc3", DisplayName: "Account 3", Type: "outlook"},
	}
	m := newTestMultiAccountModel(accs, "acc1")
	m.openAccountOverlay()

	// Navigate down with 'j'
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.accountCursor != 1 {
		t.Errorf("expected cursor 1 after 'j', got %d", m.accountCursor)
	}

	// Navigate down with 'down' arrow
	m.key(tea.KeyMsg{Type: tea.KeyDown})
	if m.accountCursor != 2 {
		t.Errorf("expected cursor 2 after Down arrow, got %d", m.accountCursor)
	}

	// Wrap around down
	m.key(tea.KeyMsg{Type: tea.KeyDown})
	if m.accountCursor != 0 {
		t.Errorf("expected cursor 0 after wrap-around down, got %d", m.accountCursor)
	}

	// Navigate up with 'k'
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if m.accountCursor != 2 {
		t.Errorf("expected cursor 2 after 'k' wrap-around up, got %d", m.accountCursor)
	}

	// Select with Enter
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if m.accountOverlayOpen {
		t.Error("expected account overlay to close after selection")
	}
	if m.Config().SelectedAccount != "acc3" {
		t.Errorf("expected SelectedAccount 'acc3', got %q", m.Config().SelectedAccount)
	}
}

// Digits used to jump straight to an account from the index and detail
// views, with no dialog; only the picker's own digits do that now.
func TestAccountSwitch_DigitsOutsidePickerDoNothing(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "acc1", DisplayName: "Account 1", Type: "gmail"},
		{Name: "acc2", DisplayName: "Account 2", Type: "jmap"},
	}
	for _, mode := range []int{modeIndex, modeDetail} {
		m := newTestMultiAccountModel(accs, "acc1")
		m.mode = mode
		m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
		if m.Config().SelectedAccount != "acc1" || m.accountOverlayOpen {
			t.Errorf("mode %d: '2' switched to %q or opened the picker", mode, m.Config().SelectedAccount)
		}
	}
}

// Accounts are chosen only through the F3 picker. The old aliases -- A for
// the picker, [ and ] to cycle -- switched or opened things on a stray key
// press; they must now do nothing.
func TestAccountSwitch_NoAliasesOutsidePicker(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "acc1", DisplayName: "Account 1", Type: "gmail"},
		{Name: "acc2", DisplayName: "Account 2", Type: "jmap"},
		{Name: "acc3", DisplayName: "Account 3", Type: "outlook"},
	}
	for _, mode := range []int{modeIndex, modeDetail} {
		m := newTestMultiAccountModel(accs, "acc1")
		m.mode = mode
		for _, r := range []rune{']', '[', 'A'} {
			m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			if m.Config().SelectedAccount != "acc1" || m.accountOverlayOpen {
				t.Fatalf("mode %v: %q switched to %q or opened the picker (%v)", mode, r, m.Config().SelectedAccount, m.accountOverlayOpen)
			}
		}
	}
}

func TestAccountSwitch_MenuOption(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "acc1", DisplayName: "Account 1", Type: "gmail"},
		{Name: "acc2", DisplayName: "Account 2", Type: "jmap"},
	}
	m := newTestMultiAccountModel(accs, "acc1")

	// Open menu with 'm'
	m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	if !m.menuOpen {
		t.Fatal("expected menuOpen to be true")
	}

	// Move cursor to "Switch Account"
	for m.activeMenuEntries()[m.menuCursor].label != "Switch Account" {
		m.key(tea.KeyMsg{Type: tea.KeyDown})
	}

	// Press Enter to open account overlay
	m.key(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen to be true after selecting 'Switch Account' from menu")
	}
	if m.menuOpen {
		t.Error("expected menuOpen to be false after selection")
	}
}

func TestAccountSwitch_RenderOverlay(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal", Type: "gmail", Username: "me@gmail.com"},
		{Name: "work", DisplayName: "Work", Type: "jmap", Username: "me@work.com"},
	}
	m := newTestMultiAccountModel(accs, "personal")
	m.accountOverlayOpen = true

	view := m.View()
	if !strings.Contains(view, "SWITCH ACCOUNT") {
		t.Error("expected view to contain 'SWITCH ACCOUNT'")
	}
	if !strings.Contains(view, "Personal") {
		t.Error("expected view to contain 'Personal'")
	}
	if !strings.Contains(view, "Work") {
		t.Error("expected view to contain 'Work'")
	}
	if strings.Contains(view, "● Active") {
		t.Error("expected view not to contain '● Active'")
	}
	if !strings.Contains(view, "●=active") {
		t.Error("expected view to contain '●=active'")
	}
	if !strings.Contains(view, "[1]") || !strings.Contains(view, "●") {
		t.Error("expected view to contain '[1]' and '●' for active account")
	}
}

func TestAccountSwitch_F3KeyOpensOverlay(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal", Type: "gmail"},
		{Name: "work", DisplayName: "Work", Type: "jmap"},
	}
	m := newTestMultiAccountModel(accs, "personal")
	m.accountOverlayOpen = false

	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyF3})
	m = res.(*tuiModel)
	if !m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen=true after F3 key")
	}
}

func TestAccountSwitch_RenderOverlay_ContainsLoginHint(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "work", DisplayName: "Work", Type: "outlook"},
	}
	m := newTestMultiAccountModel(accs, "work")
	m.accountOverlayOpen = true

	view := m.View()
	if !strings.Contains(view, "l: Login") {
		t.Errorf("expected overlay to contain 'l: Login', got: %s", view)
	}
}

func TestAccountSwitch_OverlayLoginKeyTriggersCmd(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "work", DisplayName: "Work", Type: "outlook"},
	}
	m := newTestMultiAccountModel(accs, "work")
	m.accountOverlayOpen = true

	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	_ = res.(*tuiModel)
	if cmd == nil {
		t.Fatal("expected non-nil tea.Cmd for 'l' key in account overlay")
	}
}

func TestAccountSwitch_AccountLoginFinishedMsg(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal", Type: "gmail"},
		{Name: "work", DisplayName: "Work", Type: "outlook"},
	}
	m := newTestMultiAccountModel(accs, "personal")
	m.accountOverlayOpen = true

	// Failure case
	failMsg := accountLoginFinishedMsg{
		acc: accs[1],
		err: errors.New("login failed"),
	}
	res, _ := m.Update(failMsg)
	m = res.(*tuiModel)
	if !m.showError || m.accountOverlayOpen {
		t.Errorf("expected showError=true, accountOverlayOpen=false on login error; got showError=%v overlay=%v", m.showError, m.accountOverlayOpen)
	}

	// Success case
	m.showError = false
	m.err = nil
	m.accountOverlayOpen = true
	successMsg := accountLoginFinishedMsg{
		acc: accs[1],
		err: nil,
	}
	res, _ = m.Update(successMsg)
	m = res.(*tuiModel)
	if m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen=false on login success")
	}
	if m.Config().SelectedAccount != "work" {
		t.Errorf("expected selected account 'work', got %q", m.Config().SelectedAccount)
	}
}

func TestHandleErrorKey_InteractiveAuthKeys(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "work", DisplayName: "Work", Type: "outlook"},
	}
	m := newTestMultiAccountModel(accs, "work")

	// Triggering 'a' when auth error is shown opens account overlay
	m.showError = true
	m.err = mailclient.ErrInteractiveAuthRequired
	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	m = res.(*tuiModel)
	if !m.accountOverlayOpen {
		t.Error("expected accountOverlayOpen=true after pressing 'a' on auth error")
	}
	if m.showError {
		t.Error("expected showError=false after pressing 'a'")
	}
	if cmd != nil {
		t.Error("expected nil cmd for 'a'")
	}

	// Triggering 'l' when auth error is shown initiates login
	m.accountOverlayOpen = false
	m.showError = true
	m.err = mailclient.ErrInteractiveAuthRequired
	res, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m = res.(*tuiModel)
	if m.showError {
		t.Error("expected showError=false after pressing 'l'")
	}
	if cmd == nil {
		t.Fatal("expected non-nil tea.Cmd for 'l' on auth error")
	}
}

func TestHandleErrorKey_InteractiveAuthKeys_Gmail(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "personal", DisplayName: "Personal Gmail", Type: "gmail"},
	}
	m := newTestMultiAccountModel(accs, "personal")

	m.showError = true
	m.err = mailclient.ErrInteractiveAuthRequired
	res, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'l'}})
	m = res.(*tuiModel)
	if m.showError {
		t.Error("expected showError=false after pressing 'l'")
	}
	if cmd == nil {
		t.Fatal("expected non-nil tea.Cmd for 'l' on auth error")
	}
}

func TestAccountSwitch_ShowLoadAndDismiss(t *testing.T) {
	accs := []cfg_acc.AccountConfig{
		{Name: "acc1", DisplayName: "Account 1", Type: "gmail"},
		{Name: "acc2", DisplayName: "Account 2", Type: "jmap"},
	}
	m := newTestMultiAccountModel(accs, "acc1")
	m.emails = nil
	m.showLoad = "Downloading..."

	// A background poll finishing must not clear another operation's indicator.
	res, _ := m.Update(bgCheckDoneMsg{folder: "INBOX"})
	m = res.(*tuiModel)
	if m.showLoad != "Downloading..." {
		t.Errorf("background bgCheckDoneMsg cleared showLoad, got %q", m.showLoad)
	}

	// A foreground load returning clears showLoad.
	res, _ = m.Update(bgCheckDoneMsg{folder: "INBOX", foreground: true})
	m = res.(*tuiModel)
	if m.showLoad != "" {
		t.Errorf("expected showLoad to be empty after bgCheckDoneMsg, got %q", m.showLoad)
	}

	// Esc dismisses showLoad
	m.showLoad = "Downloading..."
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = res.(*tuiModel)
	if m.showLoad != "" {
		t.Errorf("expected showLoad to be cleared after Esc, got %q", m.showLoad)
	}

	// q dismisses showLoad
	m.showLoad = "Downloading..."
	res, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	m = res.(*tuiModel)
	if m.showLoad != "" {
		t.Errorf("expected showLoad to be cleared after q, got %q", m.showLoad)
	}
	if m.done {
		t.Error("expected q to dismiss showLoad rather than quitting immediately")
	}
}

// A load that changes the server cannot be recalled, so Esc and q must not hide
// it: the dialog stays, and says why, until the result arrives.
func TestShowLoad_EscDoesNotHideServerChange(t *testing.T) {
	accs := []cfg_acc.AccountConfig{{Name: "acc1", DisplayName: "Account 1", Type: "gmail"}}
	for _, load := range []string{loadUnspamming, loadMovingSpam} {
		for _, k := range []tea.KeyMsg{{Type: tea.KeyEsc}, {Type: tea.KeyRunes, Runes: []rune{'q'}}} {
			m := newTestMultiAccountModel(accs, "acc1")
			m.showLoad = load
			res, _ := m.Update(k)
			m = res.(*tuiModel)
			if m.showLoad != load || m.done {
				t.Fatalf("%q during %q: showLoad=%q done=%v; want the load kept", k.String(), load, m.showLoad, m.done)
			}
			if view := m.renderLoadingOverlay(); !strings.Contains(view, "cannot be canceled") {
				t.Errorf("%q during %q: the dialog does not say it cannot be canceled:\n%s", k.String(), load, view)
			}
		}
	}
}

// A busy notice that covers the list keeps keys off it. They used to pass
// through: "d" under "Unspamming..." deleted whichever message the hidden
// cursor was on. While a folder downloads, the keys that lead elsewhere --
// f for the folder tree -- still work.
func TestShowLoad_KeysDoNotActUnderIt(t *testing.T) {
	accs := []cfg_acc.AccountConfig{{Name: "acc1", DisplayName: "Account 1", Type: "gmail"}}
	m := newTestMultiAccountModel(accs, "acc1")
	m.currentF = "INBOX"
	m.rawEmails = []email.Email{{ID: "a", Subject: "a"}, {ID: "b", Subject: "b"}}
	m.rebuildVisibleEmails()
	m.eIdx, m.selectedID = 0, "a"
	m.showLoad = loadUnspamming

	for _, k := range []tea.KeyMsg{{Type: tea.KeyDown}, {Type: tea.KeyRunes, Runes: []rune{'d'}}} {
		res, _ := m.Update(k)
		m = res.(*tuiModel)
	}
	if m.eIdx != 0 || len(m.pendingEmails) != 0 || len(m.emails) != 2 {
		t.Errorf("keys acted under %q: eIdx=%d pending=%v rows=%d", loadUnspamming, m.eIdx, m.pendingEmails, len(m.emails))
	}

	m.showLoad = "Downloading..."
	res, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'f'}})
	if m = res.(*tuiModel); !m.treeOpen {
		t.Error("f did not open the folder tree while a folder was downloading")
	}
}

// Under --read-only the menu's "Move to Spam" and the tagged bulk move are
// refused where they start, as their keys are. The menu path used to remove
// the row and mark it, which also trains the filter and records an override:
// local records of a move that never happened.
func TestReadOnly_MenuSpamAndBulkMoveRefused(t *testing.T) {
	accs := []cfg_acc.AccountConfig{{Name: "acc1", DisplayName: "Account 1", Type: "gmail"}}
	setup := func() *tuiModel {
		m := newTestMultiAccountModel(accs, "acc1")
		m.cfg.ReadOnly = true
		m.currentF = "INBOX"
		m.rawEmails = []email.Email{{ID: "a", Subject: "a"}, {ID: "b", Subject: "b"}}
		m.rebuildVisibleEmails()
		m.eIdx, m.selectedID = 0, "a"
		return m
	}

	m := setup()
	m.menuOpen = true
	m.menuIndex = 1
	for i, e := range m.activeMenuEntries() {
		if e.label == "Move to Spam" {
			m.menuCursor = i
			break
		}
	}
	m.handleMenuSelection()
	if len(m.emails) != 2 || len(m.pendingEmails) != 0 || m.showError {
		t.Errorf("menu spam under --read-only: rows=%d pending=%v error=%v", len(m.emails), m.pendingEmails, m.showError)
	}
	assertReadOnlyNotice(t, m, "Simulated: would mark as spam 1 message — nothing changed")

	m = setup()
	m.taggedIDs = map[email.ID]bool{"a": true, "b": true}
	m.executeBulkMoveToFolder(label.FromServer("Archive"))
	if len(m.emails) != 2 || len(m.pendingEmails) != 0 || m.showError {
		t.Errorf("bulk move under --read-only: rows=%d pending=%v error=%v", len(m.emails), m.pendingEmails, m.showError)
	}
	assertReadOnlyNotice(t, m, "Simulated: would move 2 to Archive — nothing changed")
}

// The sign-in the TUI starts carries --read-only on, so the child does not
// load the configuration as a writer.
func TestLoginArgsCarryReadOnly(t *testing.T) {
	accs := []cfg_acc.AccountConfig{{Name: "acc1", Type: "outlook"}}
	m := newTestMultiAccountModel(accs, "acc1")
	if got := strings.Join(m.loginArgs("acc1"), " "); got != "account login acc1" {
		t.Errorf("plain session: %q", got)
	}
	m.cfg.ReadOnly = true
	if got := strings.Join(m.loginArgs("acc1"), " "); got != "--read-only account login acc1" {
		t.Errorf("read-only session: %q", got)
	}
	m.cfg.DryRun = true
	if got := strings.Join(m.loginArgs("acc1"), " "); got != "--dry-run account login acc1" {
		t.Errorf("dry-run session: %q", got)
	}
}
