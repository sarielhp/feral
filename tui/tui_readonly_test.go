package tui

import (
	"github.com/sarielhp/feral/cache/cachedir"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"

	tea "github.com/charmbracelet/bubbletea"
)

func TestTUI_ReadOnly_TopBarAndAccountOverlay(t *testing.T) {
	cfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "Personal", Accounts: []cfg_acc.AccountConfig{
		{Name: "Personal", DisplayName: "Personal", Type: "gmail", ReadOnly: true},
		{Name: "Work", DisplayName: "Work", Type: "jmap", ReadOnly: false},
	}, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	mockClient := &mailclient.MockMailClient{
		Cfg: cfg,
		LabelItems: []cfg_acc.Item{
			{Name: "INBOX", FullName: "INBOX"},
		},
	}

	m := newTuiModel(mockClient, "INBOX", nil)
	m.width = 80
	m.height = 24

	topBar := renderTopBar(m)
	if !strings.Contains(topBar, "[READ-ONLY]") {
		t.Errorf("expected top bar to contain [READ-ONLY], got: %q", topBar)
	}

	overlay := renderAccountOverlay(m)
	if !strings.Contains(overlay, "[RO]") {
		t.Errorf("expected account overlay to contain [RO], got: %q", overlay)
	}
	if strings.Contains(overlay, "● Active") {
		t.Errorf("expected account overlay not to contain '● Active', got: %q", overlay)
	}
	if !strings.Contains(overlay, "●=active") {
		t.Errorf("expected account overlay to contain '●=active', got: %q", overlay)
	}
}

// The read-only tag stays in the title at every width: the folder
// name shortens first, then "[READ-ONLY]" shortens to "[RO]", and
// neither is dropped outright -- at 60 columns the tag used to
// vanish entirely, and at 40 the whole title still fits its width.
func TestTUI_ReadOnly_TopBarMarkerAtEveryWidth(t *testing.T) {
	for _, width := range []int{40, 60, 80, 120} {
		cfg := &cfg_g.Config{ReadOnly: true, SelectedAccount: "Personal", Accounts: []cfg_acc.AccountConfig{
			{Name: "Personal", DisplayName: "Personal", Type: "gmail", ReadOnly: true},
		}, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
		mockClient := &mailclient.MockMailClient{Cfg: cfg, LabelItems: []cfg_acc.Item{
			{Name: "INBOX", FullName: "INBOX"},
		}}
		m := newTuiModel(mockClient, "INBOX", nil)
		m.width, m.height = width, 24
		for range 30 {
			m.rawEmails = append(m.rawEmails, email.Email{Subject: "x"})
		}
		plain := email.StripEscapeSequences(renderTopBar(m))
		if !strings.Contains(plain, "[RO]") && !strings.Contains(plain, "[READ-ONLY]") {
			t.Errorf("width %d: read-only marker lost: %q", width, plain)
		}
		if width >= 80 && !strings.Contains(plain, "[READ-ONLY]") {
			t.Errorf("width %d: room for the full tag, got the short one: %q", width, plain)
		}
		if w := len([]rune(plain)); w > width {
			t.Errorf("width %d: top bar is %d cells: %q", width, w, plain)
		}
		if width == 60 {
			// The folder gave way first, and the unread count --
			// ahead of the folder's tail, not cut off by it -- stayed.
			if strings.Contains(plain, "INBOX") {
				t.Errorf("width 60: folder was not shortened first: %q", plain)
			}
			if !strings.Contains(plain, "30 unread") {
				t.Errorf("width 60: unread count lost: %q", plain)
			}
		}
	}
}

func TestTUI_ReadOnly_ActionKeysIntercepted(t *testing.T) {
	cfg := &cfg_g.Config{ReadOnly: true, Accounts: []cfg_acc.AccountConfig{
		{Name: "Personal", Type: "gmail", ReadOnly: true},
	}, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	mockClient := &mailclient.MockMailClient{
		Cfg: cfg,
	}

	m := newTuiModel(mockClient, "INBOX", nil)
	m.emails = []email.Email{
		{ID: "msg1", Subject: "Test Email", FromEmail: "sender@example.com"},
	}
	m.eIdx = 0
	m.selectedID = "msg1"

	// Archive key 'E'
	m2, _ := m.archiveCurrentEmail()
	mMod := m2.(*tuiModel)
	assertReadOnlyNotice(t, mMod, "Simulated: would archive 1 message — nothing changed")

	// Spam key 's'
	m2, _ = m.spamCurrentEmail()
	mMod = m2.(*tuiModel)
	assertReadOnlyNotice(t, mMod, "Simulated: would mark as spam 1 message — nothing changed")

	// Delete key 'd'
	m2, _ = m.deleteCurrentEmail()
	mMod = m2.(*tuiModel)
	assertReadOnlyNotice(t, mMod, "Simulated: would delete 1 message — nothing changed")

	// Unspam key 'U'
	m2, _ = m.unspamCurrentEmail()
	mMod = m2.(*tuiModel)
	assertReadOnlyNotice(t, mMod, "Simulated: would unspam 1 message — nothing changed")
}

func TestTUI_ReadOnly_SendBlocked(t *testing.T) {
	cfg := &cfg_g.Config{ReadOnly: true, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	mockClient := &mailclient.MockMailClient{Cfg: cfg}

	m := newTuiModel(mockClient, "INBOX", nil)
	m.mode = modeCompose
	m.compose = &composeState{
		From:    "user@example.com",
		To:      "dest@example.com",
		Subject: "Test",
		Body:    "Hello",
	}

	m2, _ := m.kCompose(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	mMod := m2.(*tuiModel)

	if !mMod.showError || mMod.err == nil || !strings.Contains(strings.ToLower(mMod.err.Error()), "sending is disabled in read-only mode") {
		t.Errorf("expected send disabled error, got: %v", mMod.err)
	}
}

func TestTUI_FolderReadOnly_TopBar(t *testing.T) {
	cfg := &cfg_g.Config{ReadOnly: false, SelectedAccount: "Work", Accounts: []cfg_acc.AccountConfig{
		{
			Name:            "Work",
			Type:            "jmap",
			ReadOnly:        false,
			ReadOnlyFolders: []string{"Archive", "Receipts"},
		},
	}, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	mockClient := &mailclient.MockMailClient{
		Cfg: cfg,
		LabelItems: []cfg_acc.Item{
			{Name: "INBOX", FullName: "INBOX"},
			{Name: "Archive", FullName: "Archive"},
		},
	}

	// 1. INBOX: writable
	mInbox := newTuiModel(mockClient, "INBOX", nil)
	mInbox.width = 80
	mInbox.height = 24
	topInbox := renderTopBar(mInbox)
	if strings.Contains(topInbox, "[READ-ONLY]") || strings.Contains(topInbox, "[RO-FOLDER]") {
		t.Errorf("expected INBOX not to be marked read-only, got: %q", topInbox)
	}

	// 2. Archive: read-only folder
	mArchive := newTuiModel(mockClient, "Archive", nil)
	mArchive.width = 80
	mArchive.height = 24
	topArchive := renderTopBar(mArchive)
	if !strings.Contains(topArchive, "[RO-FOLDER]") {
		t.Errorf("expected Archive to contain [RO-FOLDER], got: %q", topArchive)
	}
	if strings.Contains(topArchive, "[READ-ONLY]") {
		t.Errorf("expected Archive not to be whole-account [READ-ONLY], got: %q", topArchive)
	}
}

func TestTUI_FolderReadOnly_LockKeyToggle(t *testing.T) {
	cfg := &cfg_g.Config{ReadOnly: false, Accounts: []cfg_acc.AccountConfig{
		{Name: "Work", Type: "jmap", ReadOnly: false},
	}, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	mockClient := &mailclient.MockMailClient{Cfg: cfg}
	m := newTuiModel(mockClient, "INBOX", nil)
	m.emails = []email.Email{
		{ID: "msg1", Subject: "Test", FromEmail: "sender@example.com"},
	}
	m.eIdx = 0
	m.selectedID = "msg1"

	if m.isReadOnly() {
		t.Fatalf("expected folder initially writable")
	}

	// Press 'L' to lock
	m2, _ := m.kIndexActions(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'L'}})
	mMod := m2.(*tuiModel)
	if !mMod.isReadOnly() {
		t.Errorf("expected isReadOnly=true after pressing 'L'")
	}
	if mMod.showError || mMod.err != nil || !strings.Contains(mMod.notice, "locked as read-only") {
		t.Errorf("expected lock confirmation notice, got notice %q, err %v", mMod.notice, mMod.err)
	}

	// Action key 'd' must be blocked while locked
	m3, _ := mMod.deleteCurrentEmail()
	mMod3 := m3.(*tuiModel)
	assertReadOnlyNotice(t, mMod3, "Simulated: would delete 1 message — nothing changed")

	// Press 'L' again to unlock
	m4, _ := mMod.kIndexActions(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'L'}})
	mMod4 := m4.(*tuiModel)
	if mMod4.isReadOnly() {
		t.Errorf("expected isReadOnly=false after pressing 'L' again")
	}
	if mMod4.showError || mMod4.err != nil || !strings.Contains(mMod4.notice, "unlocked") {
		t.Errorf("expected unlock confirmation notice, got notice %q, err %v", mMod4.notice, mMod4.err)
	}
}

// Marking tagged messages read is refused under read-only, as marking one is.
// It used to simulate the change and report "Marked N message(s) as read".
func TestTUI_ReadOnly_BulkMarkReadRefused(t *testing.T) {
	cfg := &cfg_g.Config{ReadOnly: true, Accounts: []cfg_acc.AccountConfig{
		{Name: "Personal", Type: "gmail", ReadOnly: true},
	}, Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir())}
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.rawEmails = []email.Email{{ID: "msg1"}, {ID: "msg2"}}
	m.rebuildVisibleEmails()
	m.taggedIDs = map[email.ID]bool{"msg1": true, "msg2": true}

	for _, read := range []bool{true, false} {
		m.err, m.showError = nil, false
		m2, cmd := m.bulkMarkReadTagged(read)
		mMod := m2.(*tuiModel)
		if !onlyNoticeExpiry(cmd) {
			t.Errorf("read=%v: a command was dispatched under read-only", read)
		}
		want := "Simulated: would mark read 2 messages — nothing changed"
		if !read {
			want = "Simulated: would mark unread 2 messages — nothing changed"
		}
		assertReadOnlyNotice(t, mMod, want)
		for _, e := range mMod.emails {
			if e.IsRead {
				t.Errorf("read=%v: %s changed although the action was refused", read, e.ID)
			}
		}
	}
}
