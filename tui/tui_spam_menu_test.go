package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/terminal"
)

func setupTestSpamMenuModel(t *testing.T, readOnly bool) (*tuiModel, *mailclient.MockMailClient) {
	t.Helper()
	tempDir := t.TempDir()
	cfg := &cfg_g.Config{
		Paths: cfg_g.Paths{CacheRoot: tempDir}, AccountCache: cachedir.At(tempDir),
		ReadOnly: readOnly,
	}
	mock := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX"}
	m := newTuiModel(mock, "INBOX", nil)
	m.cfg = cfg
	m.width = 80
	m.height = 24
	m.rawEmails = []email.Email{
		{ID: "msg-1", Subject: "First", EmailDate: time.Now()},
		{ID: "msg-2", Subject: "Second", EmailDate: time.Now()},
	}
	m.rebuildVisibleEmails()
	m.eIdx = 0
	m.selectedID = "msg-1"
	return m, mock
}

// F5 opens the dialog; Enter on the first entry learns the current message as
// spam and gives it the [SPAM] badge in place -- it is not moved.
func TestSpamMenu_SpamCurrentLearnsWithoutMoving(t *testing.T) {
	m, mock := setupTestSpamMenuModel(t, false)

	press(m, "f5")
	if !m.spamMenuOpen {
		t.Fatal("expected spamMenuOpen=true after F5")
	}
	if m.spamMenuCursor != 0 {
		t.Fatalf("expected cursor at first entry, got %d", m.spamMenuCursor)
	}

	press(m, "enter")
	if m.spamMenuOpen {
		t.Error("expected dialog to close after Enter")
	}
	if !emailIsSpam(m, "msg-1") {
		t.Error("expected msg-1 to carry the [SPAM] badge")
	}
	if len(m.emails) != 2 {
		t.Errorf("learning must not remove the message, emails=%d", len(m.emails))
	}
	if len(mock.MovedEmails) != 0 {
		t.Errorf("learning must not move the message, moves=%d", len(mock.MovedEmails))
	}
}

func TestSpamMenu_NavigationWraps(t *testing.T) {
	m, _ := setupTestSpamMenuModel(t, false)
	press(m, "f5")

	press(m, "k") // up from first wraps to last
	if m.spamMenuCursor != len(m.spamMenuItems())-1 {
		t.Errorf("up from first should wrap to last, got %d", m.spamMenuCursor)
	}
	press(m, "j") // down from last wraps to first
	if m.spamMenuCursor != 0 {
		t.Errorf("down from last should wrap to first, got %d", m.spamMenuCursor)
	}
	press(m, "esc")
	if m.spamMenuOpen {
		t.Error("expected dialog to close on Esc")
	}
}

// "Move all [SPAM]" targets every message in the folder carrying the [SPAM]
// badge, and the accepted moves drop those messages from the index.
func TestSpamMenu_FlushMovesAllSpamBadged(t *testing.T) {
	m, _ := setupTestSpamMenuModel(t, false)
	m.rawEmails[0].IsSpam = true
	m.rawEmails[1].IsSpam = true
	if got := m.spamCount(); got != 2 {
		t.Fatalf("spamCount=%d, want 2", got)
	}

	model, _ := m.handleMarkedSpamDone(markedSpamDoneMsg{ids: m.spamIDs()})
	mm := model.(*tuiModel)
	if len(mm.emails) != 0 {
		t.Errorf("moved messages should be removed, emails=%d", len(mm.emails))
	}
}

// A message learned as spam is the one a later flush acts on: spamCurrent
// marks it [SPAM], and spamIDs then includes it without any session marking.
func TestSpamMenu_LearnedMessageIsFlushed(t *testing.T) {
	m, _ := setupTestSpamMenuModel(t, false)
	if m.spamCount() != 0 {
		t.Fatalf("nothing should be [SPAM] initially, got %d", m.spamCount())
	}

	press(m, "f5")
	press(m, "enter") // "Spam current message" on msg-1
	if got := m.spamCount(); got != 1 {
		t.Fatalf("spamCount=%d after learning one, want 1", got)
	}
	if ids := m.spamIDs(); len(ids) != 1 || ids[0] != "msg-1" {
		t.Errorf("spamIDs=%v, want [msg-1]", ids)
	}
}

// emailIsSpam reports whether the message with id carries the [SPAM] badge.
func emailIsSpam(m *tuiModel, id email.ID) bool {
	for _, e := range m.rawEmails {
		if e.ID == id {
			return e.IsSpam
		}
	}
	return false
}

// The F5 dialog must use the terminal width, not a narrow fixed box. At 120
// columns it should be wider than the old 46-column constant.
func TestSpamMenu_DialogUsesTerminalWidth(t *testing.T) {
	m, _ := setupTestSpamMenuModel(t, false)
	m.width = 120
	m.spamMenuOpen = true

	menu := stripANSI(renderSpamMenu(m))
	maxW := 0
	for _, line := range strings.Split(menu, "\n") {
		if w := runewidth.StringWidth(line); w > maxW {
			maxW = w
		}
	}
	if maxW <= 46 {
		t.Errorf("dialog width %d did not grow with the terminal", maxW)
	}
	if maxW > m.width {
		t.Errorf("dialog width %d exceeds terminal width %d", maxW, m.width)
	}
}

// The dialog is composited over the dimmed screen, so the message list stays
// visible behind it rather than the modal replacing the whole terminal.
func TestSpamMenu_ShowsDimmedBackground(t *testing.T) {
	m, _ := setupTestSpamMenuModel(t, false)
	m.width = 100
	m.height = 30
	m.spamMenuOpen = true

	out := renderSpamMenu(m)
	if !strings.Contains(stripANSI(out), "First") {
		t.Errorf("expected the message list behind the dialog, got:\n%s", out)
	}
	if n := len(strings.Split(out, "\n")); n != m.height {
		t.Errorf("composite should fill %d lines, got %d", m.height, n)
	}
}

// dimLine darkens truecolor runs wherever they appear in an SGR sequence. The
// render package packs foreground and background into one sequence, so a
// strictly five-parameter parser would miss every coloured row.
func TestDimLine_DarkensTruecolorRuns(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"\x1b[38;2;255;255;255mx\x1b[0m", "\x1b[38;2;107;107;107mx\x1b[0m"},
		{"\x1b[48;2;204;34;34my\x1b[0m", "\x1b[48;2;85;14;14my\x1b[0m"},
		{"\x1b[38;2;255;221;68;48;2;204;34;34mz\x1b[0m", "\x1b[38;2;107;92;28;48;2;85;14;14mz\x1b[0m"},
		{"\x1b[1;38;2;255;255;255mb\x1b[0m", "\x1b[1;38;2;107;107;107mb\x1b[0m"},
		{"\x1b[38;5;196mkeep\x1b[0m", "\x1b[38;5;196mkeep\x1b[0m"},
		{"plain", "plain"},
	}
	for _, c := range cases {
		if got := dimLine(c.in); got != c.want {
			t.Errorf("dimLine(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSpamMenu_ReadOnlyRefusesSpamCurrent(t *testing.T) {
	m, _ := setupTestSpamMenuModel(t, true)
	press(m, "f5")
	press(m, "enter")

	assertReadOnlyNotice(t, m, "Simulated: would mark as spam 1 message — nothing changed")
	if emailIsSpam(m, "msg-1") {
		t.Error("read-only must not mark the message as spam")
	}
}

// Help screen: every description starts at one column, computed from
// display width, not byte length. The arrow glyphs (↓/↑/←/→) in the keys
// are three bytes each, so a byte-length column would leave the rows that
// carry them with less padding and the descriptions ragged.
func TestRenderHelp_DescsAlignByDisplayWidth(t *testing.T) {
	m := newTuiModel(nil, "", nil)
	m.width, m.height = 100, 200

	lines := strings.Split(renderHelp(m), "\n")

	// Literal column, not the layout formula restated: inside the frame's
	// 3-cell edge (border and padding), a 2-cell cursor prefix, the widest
	// key cell on the screen, and 2 spaces. If the layout changes, re-derive.
	keyW := 0
	var descs []string
	for _, e := range m.helpEntries() {
		if e.screen == "Messages" {
			keyW = max(keyW, terminal.Cells(e.keyText))
			descs = append(descs, e.desc)
		}
	}
	want := 3 + 2 + keyW + 2

	for _, desc := range descs {
		got := -1
		for _, line := range lines {
			if col := displayColumn(stripANSI(line), desc); col >= 0 {
				got = col
				break
			}
		}
		if got < 0 {
			t.Errorf("%q missing from the help screen", desc)
			continue
		}
		if got != want {
			t.Errorf("%q starts at display column %d, want %d", desc, got, want)
		}
	}
}

// displayColumn returns the terminal display column at which entry begins in
// plain (ANSI already stripped), or -1 when absent. strings.Index would return
// the byte offset, which is a different number wherever an earlier glyph —
// e.g. the 3-byte arrow runs ↓ ↑ ← → — occupies its own display columns.
func displayColumn(plain, entry string) int {
	byteIdx := strings.Index(plain, entry)
	if byteIdx < 0 {
		return -1
	}
	return runewidth.StringWidth(plain[:byteIdx])
}

// stripANSI removes escape sequences so display columns can be measured. It
// used to assume every one ended in m, and a zone marker (ESC [ N z) made it
// read on to the next m.
func stripANSI(s string) string {
	return ansi.Strip(s)
}

// helpColumnsAlign reports whether every description on the rendered help
// starts at the one display column the key column sets. Rows whose keys
// carry a multibyte arrow are the ones a byte-length column broke.
func helpColumnsAlign(m *tuiModel) bool {
	lines := strings.Split(renderHelp(m), "\n")
	keyW := 0
	var descs []string
	for _, e := range m.helpEntries() {
		if e.screen == "Messages" {
			keyW = max(keyW, terminal.Cells(e.keyText))
			descs = append(descs, e.desc)
		}
	}
	want := 3 + 2 + keyW + 2 // frame edge, cursor prefix, key column, spaces
	for _, line := range lines {
		plain := stripANSI(line)
		for _, desc := range descs {
			if col := displayColumn(plain, desc); col >= 0 && col != want {
				return false
			}
		}
	}
	return true
}

func TestDimmedOverlayKeepsBackdropAroundDialog(t *testing.T) {
	base := strings.Repeat("\x1b[38;2;200;200;200m"+strings.Repeat("x", 40)+"\x1b[0m\n", 5)
	lines := strings.Split(renderDimmedOverlay(40, 5, base, "[BOX]"), "\n")
	row := ansi.Strip(lines[2])
	if want := strings.Repeat("x", 17) + "[BOX]" + strings.Repeat("x", 18); row != want {
		t.Fatalf("dialog row = %q, want %q", row, want)
	}
	if !strings.Contains(lines[2], "38;2;84;84;84") {
		t.Fatalf("backdrop beside dialog is not dimmed: %q", lines[2])
	}
}

func TestHandleSpamClassifiedFailureRollsBackBadge(t *testing.T) {
	m := &tuiModel{
		rawEmails: []email.Email{{ID: "a", IsSpam: true}},
		emails:    []email.Email{{ID: "a", IsSpam: true}},
	}
	m.handleSpamClassified(spamClassifiedMsg{id: "a", err: errors.New("boom")})
	if m.rawEmails[0].IsSpam || m.emails[0].IsSpam || !m.showError || m.err == nil {
		t.Fatalf("badge not rolled back or error not surfaced: %+v err=%v", m.rawEmails[0], m.err)
	}
}

func TestHandleMarkedSpamDoneKeepsFailedMessages(t *testing.T) {
	m := &tuiModel{
		rawEmails: []email.Email{{ID: "a", IsSpam: true}, {ID: "b", IsSpam: true}},
		emails:    []email.Email{{ID: "a", IsSpam: true}, {ID: "b", IsSpam: true}},
	}
	m.handleMarkedSpamDone(markedSpamDoneMsg{ids: []email.ID{"a", "b"}, failed: map[email.ID]error{"b": errors.New("boom")}})
	if len(m.rawEmails) != 1 || m.rawEmails[0].ID != "b" {
		t.Fatalf("failed message must stay listed, got %+v", m.rawEmails)
	}
	if !strings.Contains(m.saveStatus, "1 of 2") || !m.showError {
		t.Fatalf("partial failure not reported: %q err=%v", m.saveStatus, m.err)
	}
}

func setupCopyMenuFixture(t *testing.T, accounts []cfg_acc.AccountConfig, selected string) (*tuiModel, *[]acrossCall) {
	t.Helper()
	src := &mailclient.MockMailClient{
		BackendTypeVal: "gmail", InboxFolderVal: "INBOX",
		Cfg: &cfg_g.Config{SelectedAccount: cfg_g.AccountName(selected), Accounts: accounts, AccountCache: cachedir.At(t.TempDir())},
	}
	work := &mailclient.MockMailClient{
		BackendTypeVal: "gmail", InboxFolderVal: "INBOX",
		Cfg: &cfg_g.Config{SelectedAccount: "Work", Accounts: accounts, AccountCache: cachedir.At(t.TempDir())},
	}
	personal := &mailclient.MockMailClient{
		BackendTypeVal: "jmap", InboxFolderVal: "Inbox",
		Cfg: &cfg_g.Config{SelectedAccount: "Personal", Accounts: accounts, AccountCache: cachedir.At(t.TempDir())},
	}
	calls := new([]acrossCall)
	bk := &Backend{
		Clients: stubClients{ForAccountFn: func(_ *cfg_g.Config, acc cfg_acc.AccountConfig) (mailclient.MailClient, error) {
			switch acc.Name {
			case "Work":
				return work, nil
			case "Personal":
				return personal, nil
			default:
				return nil, errors.New("unexpected account " + acc.Name)
			}
		}},
		Transfer: stubTransfer{CopyAcrossFn: func(s, d mailclient.MailClient, ids []email.ID, dest label.Folder) ([]email.ID, int, error) {
			*calls = append(*calls, acrossCall{
				src: string(s.Config().SelectedAccount), dst: string(d.Config().SelectedAccount),
				dest: dest.String(), ids: ids,
			})
			return ids, 0, nil
		}},
	}
	m := newTuiModel(src, "INBOX", bk)
	m.cfg = src.Cfg
	m.width, m.height = 100, 30
	m.rawEmails = []email.Email{{ID: "msg-1", Subject: "Hello", Account: selected, EmailDate: time.Now()}}
	m.rebuildVisibleEmails()
	m.eIdx = 0
	m.selectedID = "msg-1"
	return m, calls
}

func TestSpamMenu_ListsOtherWritableInboxesOnly(t *testing.T) {
	accounts := []cfg_acc.AccountConfig{
		{Name: "Main", Type: "gmail"},
		{Name: "Work", Type: "gmail", DisplayName: "Work Mail"},
		{Name: "ArchiveMbox", Type: "mbox", Path: "/nonexistent"},
		{Name: "Locked", Type: "gmail", ReadOnly: true},
		{Name: "Personal", Type: "jmap"},
	}
	m, _ := setupCopyMenuFixture(t, accounts, "Main")
	targets := func() string {
		var got []string
		for _, it := range m.copyTargetItems() {
			got = append(got, it.label)
		}
		return strings.Join(got, "|")
	}
	if got, want := targets(), "Work Mail Inbox|Personal Inbox"; got != want {
		t.Fatalf("copy targets = %v, want %v", got, want)
	}
	// The first page holds one entry for them all, never one per account.
	var chooser int
	for _, it := range m.spamMenuItems() {
		switch it.kind {
		case spamMenuKindCopyChooser:
			chooser++
		case spamMenuKindCopyToInbox, spamMenuKindCopyToOwnInbox:
			t.Errorf("first page lists a target: %q", it.label)
		}
	}
	if chooser != 1 {
		t.Errorf("first page has %d copy entries, want 1", chooser)
	}

	// Unified inbox uses the selected message's own account.
	m.currentF = UnifiedInboxFolder
	m.rawEmails[0].Account = "Work"
	m.rebuildVisibleEmails()
	if got, want := targets(), "Main Inbox|Personal Inbox"; got != want {
		t.Fatalf("unified copy targets = %v, want %v", got, want)
	}
}

// Enter on the copy entry opens the inboxes; Esc there goes back to the
// actions with the copy entry selected, and Esc again closes.
func TestSpamMenu_CopyPageOpensAndGoesBack(t *testing.T) {
	accounts := []cfg_acc.AccountConfig{{Name: "Main", Type: "gmail"}, {Name: "Personal", Type: "jmap"}}
	m, _ := setupCopyMenuFixture(t, accounts, "Main")
	press(m, "f5")
	for range 3 {
		press(m, "j")
	}
	press(m, "enter")
	if !m.spamMenuOpen || !m.spamMenuCopying || m.spamMenuCursor != 0 {
		t.Fatalf("open %v copying %v cursor %d", m.spamMenuOpen, m.spamMenuCopying, m.spamMenuCursor)
	}
	if screen := ansi.Strip(m.View()); !strings.Contains(screen, "COPY MESSAGE TO INBOX") || !strings.Contains(screen, "Personal Inbox") {
		t.Errorf("copy page not drawn:\n%s", screen)
	}
	press(m, "esc")
	if !m.spamMenuOpen || m.spamMenuCopying {
		t.Fatalf("Esc on the copy page: open %v copying %v", m.spamMenuOpen, m.spamMenuCopying)
	}
	if it := m.spamMenuItems()[m.spamMenuCursor]; it.kind != spamMenuKindCopyChooser {
		t.Errorf("back on %q, want the copy entry", it.label)
	}
	press(m, "esc")
	if m.spamMenuOpen {
		t.Error("second Esc left the menu open")
	}
	press(m, "f5")
	if m.spamMenuCopying {
		t.Error("reopening F5 showed the copy page")
	}
}

func TestSpamMenu_CopyToAccountInbox(t *testing.T) {
	accounts := []cfg_acc.AccountConfig{
		{Name: "Main", Type: "gmail"},
		{Name: "Personal", Type: "jmap", DisplayName: "Personal"},
	}
	m, calls := setupCopyMenuFixture(t, accounts, "Main")
	press(m, "f5")
	for range 3 {
		press(m, "j")
	}
	press(m, "enter") // the copy entry opens the inboxes; Personal is first
	cmd := press(m, "enter")
	if m.showLoad != loadCopyingAccount || !m.loadIsMutation() {
		t.Fatalf("busy = %q; want loadCopyingAccount", m.showLoad)
	}
	if cmd == nil {
		t.Fatal("expected copy command")
	}
	_, _ = m.Update(cmd())
	if len(*calls) != 1 {
		t.Fatalf("CopyAcross calls = %+v; want 1", *calls)
	}
	c := (*calls)[0]
	if c.src != "Main" || c.dst != "Personal" || c.dest != "Inbox" || len(c.ids) != 1 || c.ids[0] != "msg-1" {
		t.Errorf("CopyAcross(%+v) unexpected", c)
	}
	if m.showLoad != "" || m.showError || len(m.emails) != 1 {
		t.Fatalf("after copy: load=%q err=%v emails=%d", m.showLoad, m.err, len(m.emails))
	}
	// The outcome must be on screen: it used to go to saveStatus, which the
	// list never draws, so a copy that landed looked like nothing happened.
	if screen := ansi.Strip(m.View()); !strings.Contains(screen, "Copied message to Personal Inbox") {
		t.Errorf("copy confirmation not drawn; screen:\n%s", screen)
	}

	m.handleAccountCopyDone(accountCopyDoneMsg{dest: "Personal Inbox", existed: 1})
	if screen := ansi.Strip(m.View()); !strings.Contains(screen, "Already in Personal Inbox; nothing copied") {
		t.Errorf("duplicate notice not drawn; screen:\n%s", screen)
	}
}

func TestSpamMenu_CopyFromMboxAndRefusals(t *testing.T) {
	accounts := []cfg_acc.AccountConfig{
		{Name: "Local", Type: "mbox", Path: "/nonexistent", ReadOnly: true},
		{Name: "Work", Type: "gmail"},
	}
	m, calls := setupCopyMenuFixture(t, accounts, "Local")
	m.client.(*mailclient.MockMailClient).BackendTypeVal = "mbox"

	press(m, "f5")
	for range 3 {
		press(m, "j")
	}
	press(m, "enter") // the copy entry opens the inboxes; Work is first
	cmd := press(m, "enter")
	if cmd == nil {
		t.Fatal("copying from a read-only mbox source to a writable account must succeed")
	}
	_, _ = m.Update(cmd())
	if len(*calls) != 1 || m.showError {
		t.Fatalf("copy from mbox: calls=%+v err=%v", *calls, m.err)
	}

	m.cfg.ReadOnly = true
	_, _ = m.copyCurrentToAccountInbox("Work")
	if len(*calls) != 1 {
		t.Errorf("global --read-only: calls=%d", len(*calls))
	}
	assertReadOnlyNotice(t, m, "Simulated: would copy 1 to Work Inbox — nothing changed")

	m.cfg.ReadOnly = false
	m.cfg.DryRun = true
	m.showError = false
	m.notice = ""
	_, _ = m.copyCurrentToAccountInbox("Work")
	if len(*calls) != 1 {
		t.Errorf("--dry-run: calls=%d", len(*calls))
	}
	assertReadOnlyNotice(t, m, "Simulated: would copy 1 to Work Inbox — nothing changed")
}
