package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/related"
)

var convTestNow = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

// writeLabelsCache seeds an account cache's folder list, as a backend
// that listed its folders would have left it.
func writeLabelsCache(t *testing.T, acc cachedir.Account, labels string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(acc.Path(), "labels_cache.json"), []byte(labels), 0o600); err != nil {
		t.Fatal(err)
	}
}

func convRaw(id, subject, messageID, refs string, date time.Time) []byte {
	head := fmt.Sprintf("Message-ID: <%s@x>\r\nDate: %s\r\nFrom: Alice <alice@example.com>\r\nTo: me@example.com\r\nSubject: %s\r\n",
		messageID, date.Format(time.RFC1123Z), subject)
	if refs != "" {
		head += "References: <" + refs + "@x>\r\nIn-Reply-To: <" + refs + "@x>\r\n"
	}
	return []byte(head + "\r\nbody of " + id + "\r\n")
}

// storeThreadRaws stores each raw message in acc, an hour apart
// from base in ID order, for the thread fixtures below and in the
// LLM thread tests.
func storeThreadRaws(t *testing.T, acc cachedir.Account, base time.Time, raws map[email.ID][]byte) {
	t.Helper()
	ids := make([]email.ID, 0, len(raws))
	for id := range raws {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for i, id := range ids {
		if err := msg.Store(acc, id, raws[id], base.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
}

// conversationFixture is a session whose cache holds a three-message
// thread across INBOX and Sent: a, then b replying to a, then c replying
// to b with truncated References. The stub builder mirrors the runner's:
// build over the real cache reader and save the result set.
func conversationFixture(t *testing.T, mutate func(*cfg_g.Config)) (*tuiModel, cachedir.Account) {
	t.Helper()
	acc := cachedir.At(t.TempDir())
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	raws := map[email.ID][]byte{
		"a": convRaw("a", "hi", "a", "", base),
		"b": convRaw("b", "Re: hi", "b", "a", base.Add(time.Hour)),
		"c": convRaw("c", "Re: hi", "c", "b", base.Add(2*time.Hour)),
	}
	storeThreadRaws(t, acc, base, raws)
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acc, "Sent", []email.ID{"c"}); err != nil {
		t.Fatal(err)
	}
	writeLabelsCache(t, acc, `[{"Name":"INBOX","FullName":"INBOX"},{"Name":"Sent","FullName":"Sent"}]`)
	cfg := &cfg_g.Config{
		SelectedAccount: "Work",
		AccountCache:    acc,
		Accounts:        []cfg_acc.AccountConfig{{Name: "Work", Username: "me@example.com"}},
	}
	if mutate != nil {
		mutate(cfg)
	}
	mock := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX", RawMessages: raws}
	bk := &Backend{Conversation: stubConversation{Fn: func(ctx context.Context, cfg *cfg_g.Config, seed *email.Email) (related.Result, error) {
		res, err := related.Conversation(ctx, related.NewCacheReader(cfg.AccountCache), seed, related.Options{
			Now: convTestNow, OwnAddresses: cfg.OwnAddresses(),
		})
		if err == nil {
			err = virtual.Save(cfg.AccountCache, res.Mailbox())
		}
		return res, err
	}}}
	m := newTuiModel(mock, "INBOX", bk)
	m.width, m.height = 100, 40
	m.sortOption = SortDate
	m.rebuildVisibleEmails()
	return m, acc
}

// selectConversationRow puts the cursor on id in the fixture's flat date order.
func selectConversationRow(m *tuiModel, id email.ID) {
	for i, e := range m.emails {
		if e.ID == id {
			m.eIdx, m.selectedID = i, id
			return
		}
	}
}

func TestConversationOpensOldestFirstCursorOnNewest(t *testing.T) {
	m, acc := conversationFixture(t, nil)
	selectConversationRow(m, "b")
	cmd := press(m, "V")
	if cmd == nil {
		t.Fatal("V must start the build")
	}
	if m.showLoad != loadConversation {
		t.Fatalf("busy notice = %q, want %q", m.showLoad, loadConversation)
	}
	drain(t, m, cmd)
	if want := virtualFolderPrefix + "thread: Re: hi"; m.currentF != want {
		t.Fatalf("currentF = %q, want %q", m.currentF, want)
	}
	if len(m.emails) != 3 {
		t.Fatalf("rows = %d (%v), want the whole thread across folders", len(m.emails), m.emails)
	}
	for i, want := range []string{"a", "b", "c"} {
		if string(m.emails[i].ID) != want {
			t.Errorf("row %d = %s, want %s (oldest first)", i, m.emails[i].ID, want)
		}
	}
	if m.eIdx != len(m.emails)-1 || m.selectedID != "c" {
		t.Errorf("cursor = row %d on %q, want the newest (c) at the bottom", m.eIdx, m.selectedID)
	}
	vm, err := virtual.Load(acc, "thread: Re: hi")
	if err != nil {
		t.Fatal(err)
	}
	if vm.FolderMap["c"] != "Sent" || vm.FolderMap["a"] != "INBOX" {
		t.Errorf("FolderMap = %v, want each message's own folder", vm.FolderMap)
	}
}

func TestConversationFromMessageView(t *testing.T) {
	m, _ := conversationFixture(t, nil)
	selectConversationRow(m, "b")
	m.mode = modeDetail
	cmd := press(m, "V")
	if cmd == nil {
		t.Fatal("V in a message must start the build")
	}
	drain(t, m, cmd)
	if m.mode != modeIndex {
		t.Error("the conversation opens as a list, not in the message it was pressed from")
	}
	if !isVirtualView(m.currentF) || len(m.emails) != 3 || m.selectedID != "c" {
		t.Errorf("folder %q, rows %d, selected %q; want the thread open on c", m.currentF, len(m.emails), m.selectedID)
	}
}

// Leaving the conversation (Esc and Shift+← alike) returns to the folder
// with the cursor on the message V was opened from, not the folder's last
// row -- including after the folder's server listing lands again.
func TestConversationBackRestoresFolderCursor(t *testing.T) {
	m, _ := conversationFixture(t, nil)
	selectConversationRow(m, "a") // first row; b is the folder's last
	cmd := press(m, "V")
	drain(t, m, cmd)
	if !isVirtualView(m.currentF) || m.selectedID != "c" {
		t.Fatalf("conversation on %q, want the thread on c", m.selectedID)
	}
	// The reload Esc starts is not drained: the fixture's mock would answer
	// it with an empty folder. updateSelectionAfterEmailsLoaded is the
	// step that reload runs when its listing lands.
	press(m, "esc")
	if m.currentF != "INBOX" || m.selectedID != "a" || m.eIdx != 0 {
		t.Errorf("Esc back: folder %q on %q (row %d), want INBOX on a (row 0)", m.currentF, m.selectedID, m.eIdx)
	}
	m.updateSelectionAfterEmailsLoaded()
	if m.selectedID != "a" || m.eIdx != 0 {
		t.Errorf("after the folder's listing: on %q (row %d), want a (row 0)", m.selectedID, m.eIdx)
	}
	// And the same by Shift+←.
	cmd = press(m, "V")
	drain(t, m, cmd)
	if !isVirtualView(m.currentF) {
		t.Fatal("the second V did not reopen the conversation")
	}
	m.Update(backKey)
	if m.currentF != "INBOX" || m.selectedID != "a" || m.eIdx != 0 {
		t.Errorf("Shift+← back: folder %q on %q (row %d), want INBOX on a (row 0)", m.currentF, m.selectedID, m.eIdx)
	}
}

func TestConversationEscCancelsTheBuild(t *testing.T) {
	m, _ := conversationFixture(t, nil)
	m.bk.Conversation = stubConversation{Fn: func(ctx context.Context, _ *cfg_g.Config, _ *email.Email) (related.Result, error) {
		<-ctx.Done()
		return related.Result{}, ctx.Err()
	}}
	selectConversationRow(m, "b")
	before := m.currentF
	cmd := press(m, "V")
	if cmd == nil || m.showLoad != loadConversation {
		t.Fatalf("cmd = %v, notice %q; want a build under the busy notice", cmd != nil, m.showLoad)
	}
	if !m.busyBlocks("d") {
		t.Error("keys on the hidden list must stay blocked under the busy notice")
	}
	press(m, "esc")
	if m.showLoad != "" || !strings.Contains(m.saveStatus, "cancel") {
		t.Errorf("after Esc: notice %q, status %q; want the build cancelled", m.showLoad, m.saveStatus)
	}
	// The cancelled build's reply still arrives; it must open nothing.
	m.Update(cmd())
	if m.currentF != before || isVirtualView(m.currentF) || len(m.emails) != 2 {
		t.Errorf("folder %q with %d rows, want the list left alone", m.currentF, len(m.emails))
	}
	if m.showError {
		t.Errorf("a cancellation is not an error: %v", m.err)
	}
}

func TestConversationWorksReadOnlyAndDryRun(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*cfg_g.Config)
	}{
		{"read-only", func(c *cfg_g.Config) { c.ReadOnly = true }},
		{"dry-run", func(c *cfg_g.Config) { c.DryRun = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := conversationFixture(t, tc.mutate)
			selectConversationRow(m, "b")
			cmd := press(m, "V")
			if cmd == nil {
				t.Fatal("V must work here: it only reads and caches a result set")
			}
			drain(t, m, cmd)
			if !isVirtualView(m.currentF) || len(m.emails) != 3 {
				t.Errorf("folder %q, rows %d; want the conversation open", m.currentF, len(m.emails))
			}
		})
	}
}

func TestConversationWithoutAccountCacheReportsInStatusLine(t *testing.T) {
	m, _ := conversationFixture(t, func(c *cfg_g.Config) { c.AccountCache = cachedir.Account{} })
	// The fixture ran with no cache selected, so V has nothing to read.
	// No cache was selected when the model loaded, so give it rows
	// directly: V must refuse for the cache, not for want of a message.
	at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	m.rawEmails = []email.Email{
		{ID: "a", Subject: "hi", MessageID: "<a@x>", FromRaw: "Alice <alice@example.com>", EmailDate: at},
		{ID: "b", Subject: "Re: hi", MessageID: "<b@x>", References: "<a@x>", FromRaw: "Alice <alice@example.com>", EmailDate: at.Add(time.Hour)},
	}
	m.rebuildVisibleEmails()
	selectConversationRow(m, "b")
	if cmd := press(m, "V"); cmd != nil {
		t.Fatal("V with no account cache must not start a build")
	}
	if !strings.Contains(strings.ToLower(m.saveStatus), "cache") {
		t.Errorf("status = %q, want it to report the missing cache", m.saveStatus)
	}
	if isVirtualView(m.currentF) {
		t.Errorf("folder %q, want the list left alone", m.currentF)
	}
}
