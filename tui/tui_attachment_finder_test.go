package tui

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/unicodetest"

	tea "github.com/charmbracelet/bubbletea"
)

// attFinderRaw is one synthetic message with one attachment.
func attFinderRaw(id, from, filename, ctype, data string) []byte {
	b64 := base64.StdEncoding.EncodeToString([]byte(data))
	return []byte(fmt.Sprintf("Message-ID: <%s@finder.example>\r\nFrom: %s\r\nTo: Owner <owner@finder.example>\r\n"+
		"Subject: Finder %s\r\nDate: Mon, 02 Jan 2023 10:00:00 +0000\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/plain\r\n\r\nBody.\r\n"+
		"--B\r\nContent-Type: %s\r\nContent-Disposition: attachment; filename=%q\r\n"+
		"Content-Transfer-Encoding: base64\r\n\r\n%s\r\n--B--\r\n",
		id, from, id, ctype, filename, b64))
}

// attFinderModel is a model over a synthetic cache: INBOX holds three
// cached messages with one attachment each, and one, msg-uncached, whose
// body was never downloaded.
func attFinderModel(t *testing.T) (*tuiModel, cachedir.Account) {
	t.Helper()
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: acct,
		Prefs: cfg_g.Prefs{Browser: "my-browser"}}
	cfg.SelectedAccount = "finder"
	mock := &mailclient.MockMailClient{Cfg: cfg, RawMessages: map[email.ID][]byte{}}
	// msg-uncached is in the folder index but has no cached body: its body
	// lives only in RawMessages, where a prefetch finds it.
	mock.RawMessages["msg-uncached"] = attFinderRaw("msg-uncached", unicodetest.People[12].Address(), "later.pdf", "application/pdf", "later body")

	raws := []struct {
		id, from, file, ctype, data string
	}{
		{"msg-a", unicodetest.Zuzic.Address(), "report.pdf", "application/pdf", "pdf bytes"},
		{"msg-b", unicodetest.People[12].Address(), "photo.png", "image/png", "png bytes here"},
		{"msg-c", "Sender <s@finder.example>", "page.html", "text/html", "<p>hi</p>"},
	}
	var ids []email.ID
	for _, r := range raws {
		raw := attFinderRaw(r.id, r.from, r.file, r.ctype, r.data)
		if err := msg.Store(acct, email.ID(r.id), raw, time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, email.ID(r.id))
		mock.RawMessages[email.ID(r.id)] = raw
	}
	ids = append(ids, "msg-uncached")
	if err := folderindex.ReplaceAll(acct, "INBOX", ids); err != nil {
		t.Fatal(err)
	}
	m := newTuiModel(mock, "INBOX", nil)
	m.width, m.height = 100, 30
	m.currentF = "INBOX"
	// rawEmails were loaded from the cache at construction; rebuild the
	// visible list so the finder sees the same rows the list does.
	m.rebuildVisibleEmails()
	return m, acct
}

func attFinderDrain(t *testing.T, m *tuiModel, cmd tea.Cmd) {
	t.Helper()
	drain(t, m, cmd)
}

// openFinder presses A and drains the scan it starts.
func openFinder(t *testing.T, m *tuiModel) {
	t.Helper()
	attFinderDrain(t, m, press(m, "A"))
	if m.attFinder == nil || !m.attFinder.open {
		t.Fatal("A did not open the attachment finder")
	}
	if m.keyScreen() != scrAttFinder {
		t.Fatalf("after A the keys go to %s, want the finder", m.keyScreen())
	}
}

func attNames(rows []attFinderEntry) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.name
	}
	return out
}

func TestAttFinder_ListsFolderAttachments(t *testing.T) {
	m, acct := attFinderModel(t)
	_ = acct
	openFinder(t, m)
	vis := m.attFinder.visible()
	if len(vis) != 3 {
		t.Fatalf("found %d attachments, want the 3 cached ones", len(vis))
	}
	got := attNames(vis)
	if strings.Join(got, ",") != "page.html,photo.png,report.pdf" {
		t.Errorf("default sort is by name: %v", got)
	}
	// Sender and date ride along from the folder rows.
	for _, e := range vis {
		if e.sender == "" || e.fileDate == "" {
			t.Errorf("%s has no sender/date: %+v", e.name, e)
		}
	}
	if m.attFinder.uncached != 1 {
		t.Errorf("uncached = %d, want 1 (msg-uncached)", m.attFinder.uncached)
	}
	view := m.View()
	if !strings.Contains(view, "1 messages not cached yet") {
		t.Errorf("header does not name the uncached count:\n%s", view)
	}
	if !strings.Contains(view, "report.pdf") || !strings.Contains(view, "photo.png") {
		t.Errorf("view does not list the attachments:\n%s", view)
	}
}

func TestAttFinder_SortCyclesAndReverses(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	f := m.attFinder
	// o cycles name -> type -> size -> sender -> date -> name.
	for _, want := range []attSortKey{attSortType, attSortSize, attSortSender, attSortDate, attSortName} {
		press(m, "o")
		if f.sort != want {
			t.Fatalf("sort = %v, want %v", f.sort, want)
		}
		if f.cursor != 0 {
			t.Errorf("sorting did not reset the cursor: %d", f.cursor)
		}
	}
	// Size ascending: page.html (9) < report.pdf (9)... equal sizes fall to
	// the name tie-break; photo.png (14) is last either way.
	press(m, "o")
	press(m, "o")
	if f.sort != attSortSize {
		t.Fatalf("size sort not reached: %v", f.sort)
	}
	vis := f.visible()
	if vis[len(vis)-1].name != "photo.png" {
		t.Errorf("largest last: %v", attNames(vis))
	}
	// r reverses the order.
	before := attNames(vis)
	press(m, "r")
	after := attNames(f.visible())
	if after[0] != before[len(before)-1] {
		t.Errorf("reverse did not flip: %v -> %v", before, after)
	}
	press(m, "r")
	if got := attNames(f.visible()); strings.Join(got, ",") != strings.Join(before, ",") {
		t.Errorf("second reverse did not restore: %v", got)
	}
}

func TestAttFinder_FilterByNameSenderType(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	press(m, "/")
	press(m, "P")
	press(m, "H")
	press(m, "O")
	// While typing, the filter is live.
	if got := m.attFinder.visible(); len(got) != 1 || got[0].name != "photo.png" {
		t.Fatalf("filter PHO left %v", attNames(got))
	}
	press(m, "enter")
	if m.attFinder.typing {
		t.Fatal("Enter did not commit the filter")
	}
	// Reopen and clear by typing over: sender filter.
	press(m, "esc") // clears the filter (not yet typing)
	if m.attFinder.filter != "" {
		t.Fatalf("filter not cleared: %q", m.attFinder.filter)
	}
	press(m, "/")
	for _, r := range "zuzic" {
		press(m, string(r))
	}
	if got := m.attFinder.visible(); len(got) != 1 || got[0].name != "report.pdf" {
		t.Fatalf("sender filter left %v", attNames(got))
	}
	// Backspace edits the query, never closing the screen: five of them
	// ("zuzic") clear this query.
	for range 5 {
		press(m, "backspace")
	}
	if got := m.attFinder.visible(); len(got) != 3 {
		t.Errorf("cleared filter left %v", attNames(got))
	}
	// A type filter matches the content type. The filter is still being
	// typed (pressing "/" again while typing only added a slash), so this
	// types over the cleared query; quit and reopen the finder to be sure.
	press(m, "esc") // ends typing, keeping the (empty) filter
	press(m, "/")
	for _, r := range "image" {
		press(m, string(r))
	}
	if got := m.attFinder.visible(); len(got) != 1 || got[0].typ != "image/png" {
		t.Fatalf("type filter %q left %v", m.attFinder.filter, attNames(got))
	}
}

// The header counts the filter, not the whole scan: with nothing matching
// it says "0 of 3", and while the filter is being typed the footer names
// Enter (done) and Esc (clear), not a Close the key does not do.
func TestAttFinder_FilterHeaderAndTypingFooter(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	press(m, "/")
	for _, r := range "zzz" {
		press(m, string(r))
	}
	view := email.StripEscapeSequences(m.View())
	if !strings.Contains(view, "0 of 3") {
		t.Errorf("header does not count the filter:\n%s", view)
	}
	if !strings.Contains(view, "filter: zzz") {
		t.Errorf("header lost the filter:\n%s", view)
	}
	if strings.Contains(view, "3 found") {
		t.Errorf("header kept the unfiltered count:\n%s", view)
	}
	if !strings.Contains(view, "Enter: done") || !strings.Contains(view, "Esc: clear") {
		t.Errorf("typing footer does not name Enter/Esc:\n%s", view)
	}
	if strings.Contains(view, "[Esc] Close") {
		t.Errorf("typing footer still says Close:\n%s", view)
	}
	// Esc while typing clears the filter, as the footer says.
	press(m, "esc")
	if m.attFinder.typing || m.attFinder.filter != "" {
		t.Fatalf("Esc while typing: typing %v, filter %q; want cleared", m.attFinder.typing, m.attFinder.filter)
	}
	if got := m.attFinder.visible(); len(got) != 3 {
		t.Errorf("cleared filter left %v, want all 3", attNames(got))
	}
}

func TestAttFinder_OpenGoesThroughTheModalPath(t *testing.T) {
	// TestMain records the desktop opener and the configured browser; the
	// finder must reach them exactly as the modal's o does.
	openedFilesMu.Lock()
	beforeSys := len(openedFiles)
	openedFilesMu.Unlock()
	openedBrowserFilesMu.Lock()
	beforeBrowser := len(openedBrowserFiles)
	openedBrowserFilesMu.Unlock()

	m, _ := attFinderModel(t)
	openFinder(t, m)
	// Cursor is on page.html (name sort): HTML goes to the browser, through
	// email.ForBrowser in openAttachmentFile.
	attFinderDrain(t, m, press(m, "enter"))
	deadline := time.Now().Add(2 * time.Second)
	for {
		openedBrowserFilesMu.Lock()
		n := len(openedBrowserFiles)
		openedBrowserFilesMu.Unlock()
		if n > beforeBrowser {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("HTML attachment did not reach the configured browser")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// report.pdf goes to the desktop opener.
	press(m, "j")
	press(m, "j") // photo.png, then report.pdf
	attFinderDrain(t, m, press(m, "enter"))
	for {
		openedFilesMu.Lock()
		n := len(openedFiles)
		openedFilesMu.Unlock()
		if n > beforeSys {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("PDF attachment did not reach the desktop opener")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAttFinder_SaveOpensTheSaveDialog(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	press(m, "s")
	if !m.fileBrowserOpen {
		t.Fatal("s did not open the save dialog")
	}
	if m.pendingSaveAtt.Filename != "page.html" {
		t.Errorf("save dialog is for %q", m.pendingSaveAtt.Filename)
	}
	// Esc out of the dialog returns to the finder (the dialog sits above it).
	press(m, "esc")
	if m.fileBrowserOpen {
		t.Fatal("Esc did not close the save dialog")
	}
	if m.attFinder == nil || !m.attFinder.open {
		t.Fatal("finder did not survive the save dialog")
	}
}

func TestAttFinder_EscClosesThroughItsHelper(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	press(m, "esc")
	if m.attFinder != nil {
		t.Fatal("Esc kept the finder state")
	}
	if m.keyScreen() != scrList {
		t.Errorf("keys go to %s after Esc", m.keyScreen())
	}
}

func TestAttFinder_HostileFilenameIsSanitized(t *testing.T) {
	// Bidi override + CR/LF in the name: what the sender wrote never reaches
	// the screen; SanitizeLine takes the controls out, and the width holds.
	hostile := "evil\u202ename\r\n.txt"
	m, acct := attFinderModel(t)
	raw := attFinderRaw("msg-hostile", "Sender <s@finder.example>", hostile, "application/pdf", "x")
	if err := msg.Store(acct, "msg-hostile", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, "INBOX", []email.ID{"msg-hostile", "msg-a"}); err != nil {
		t.Fatal(err)
	}
	m.loadCachedEmailsForFolder("INBOX")
	openFinder(t, m)
	view := m.View()
	if strings.ContainsRune(view, '‮') || strings.Contains(view, "\r") {
		t.Errorf("bidi/CR control survived into the view:\n%s", view)
	}
	for _, line := range strings.Split(view, "\n") {
		plain := email.StripEscapeSequences(line)
		if runewidth.StringWidth(plain) > 100 {
			t.Errorf("line of %d cells at width 100: %q", runewidth.StringWidth(plain), plain)
		}
		if strings.ContainsRune(plain, '\n') {
			t.Errorf("line break inside a row: %q", plain)
		}
	}
}

func TestAttFinder_Widths(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	for _, w := range screenWidths {
		m.width, m.height = w, 30
		view := m.View()
		for _, line := range strings.Split(view, "\n") {
			plain := email.StripEscapeSequences(line)
			cells := runewidth.StringWidth(plain)
			// The header style pads to the width; every line must fit it.
			if cells > w {
				t.Errorf("at %d: line of %d cells: %q", w, cells, plain)
			}
		}
		if !strings.Contains(view, "Attachments") {
			t.Errorf("at %d: header lost:\n%s", w, view)
		}
	}
}

// fetchClient is a mail client whose PrefetchMessages writes the bodies it
// was handed, as a real backend's does: the mock's own prefetch only fails
// on listed IDs and downloads nothing, which would rescan to the same
// missing row.
type fetchClient struct {
	*mailclient.MockMailClient
	acct cachedir.Account
	saw  []email.ID
}

func (c *fetchClient) PrefetchMessagesContext(ctx context.Context, ids []email.ID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.saw = append(c.saw, ids...)
	for _, id := range ids {
		raw, ok := c.RawMessages[id]
		if !ok {
			return fmt.Errorf("no body for %s", id)
		}
		if err := msg.Store(c.acct, id, raw, time.Now()); err != nil {
			return err
		}
	}
	return nil
}

func TestAttFinder_FetchMissingThenRescans(t *testing.T) {
	m, acct := attFinderModel(t)
	fc := &fetchClient{MockMailClient: m.client.(*mailclient.MockMailClient), acct: acct}
	m.client = fc
	openFinder(t, m)
	if m.attFinder.uncached != 1 {
		t.Fatalf("uncached = %d, want 1", m.attFinder.uncached)
	}
	attFinderDrain(t, m, press(m, "f"))
	if len(fc.saw) != 1 || fc.saw[0] != "msg-uncached" {
		t.Fatalf("prefetch was asked for %v", fc.saw)
	}
	if len(m.attFinder.visible()) != 4 {
		t.Fatalf("after fetch+rescan: %d attachments, want 4 (%v)", len(m.attFinder.visible()), attNames(m.attFinder.visible()))
	}
	if m.attFinder.uncached != 0 {
		t.Errorf("uncached after fetch = %d", m.attFinder.uncached)
	}
	if m.showLoad != "" {
		t.Errorf("busy notice survived the fetch: %q", m.showLoad)
	}
}

func TestAttFinder_WholeAccountToggleRescans(t *testing.T) {
	m, acct := attFinderModel(t)
	// A cached message in another folder of the same account.
	raw := attFinderRaw("msg-other", "Sender <s@finder.example>", "other.zip", "application/zip", "zip")
	if err := msg.Store(acct, "msg-other", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, "Archive", []email.ID{"msg-other"}); err != nil {
		t.Fatal(err)
	}
	openFinder(t, m)
	if len(m.attFinder.visible()) != 3 {
		t.Fatalf("folder scope found %d", len(m.attFinder.visible()))
	}
	// a toggles to the whole account and rescans.
	attFinderDrain(t, m, press(m, "a"))
	if !m.attFinder.whole {
		t.Fatal("a did not toggle to the whole account")
	}
	names := attNames(m.attFinder.visible())
	found := false
	for _, n := range names {
		if n == "other.zip" {
			found = true
		}
	}
	if !found {
		t.Errorf("whole-account scope missed other.zip: %v", names)
	}
	// And back.
	attFinderDrain(t, m, press(m, "a"))
	if m.attFinder.whole {
		t.Fatal("a did not toggle back to the folder")
	}
	if len(m.attFinder.visible()) != 3 {
		t.Errorf("folder scope after toggle: %v", attNames(m.attFinder.visible()))
	}
}

func TestAttFinder_CursorClampsAtBothEnds(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	f := m.attFinder
	press(m, "k")
	if f.cursor != 0 {
		t.Errorf("k at the top moved to %d", f.cursor)
	}
	for i := 0; i < 10; i++ {
		press(m, "j")
	}
	if f.cursor != len(f.visible())-1 {
		t.Errorf("j past the end: cursor %d of %d", f.cursor, len(f.visible()))
	}
	for i := 0; i < 10; i++ {
		press(m, "k")
	}
	if f.cursor != 0 {
		t.Errorf("k back up: %d", f.cursor)
	}
	if problems := m.stateProblems(); len(problems) > 0 {
		t.Errorf("state problems: %v", problems)
	}
}

func TestAttFinder_ScreensFixture(t *testing.T) {
	// The awkward attachment names of the screen review, scanned from the
	// cache at three widths: no line wider than its pane.
	fixtures := screenFixtures(t)
	raw, ok := fixtures["08-attachments"]
	if !ok {
		t.Skip("08-attachments fixture not built")
	}
	dir := t.TempDir()
	acct := cachedir.At(dir)
	if err := msg.Store(acct, "screen-08", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, "INBOX", []email.ID{"screen-08"}); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: acct}
	cfg.SelectedAccount = "finder"
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.currentF = "INBOX"
	m.loadCachedEmailsForFolder("INBOX")
	for _, w := range screenWidths {
		m.width, m.height = w, 40
		openFinder(t, m)
		view := m.View()
		for _, line := range strings.Split(view, "\n") {
			plain := email.StripEscapeSequences(line)
			if cells := runewidth.StringWidth(plain); cells > w {
				t.Errorf("at %d: line of %d cells: %q", w, cells, plain)
			}
		}
		if len(m.attFinder.visible()) == 0 {
			t.Errorf("at %d: fixture found no attachments", w)
		}
		press(m, "esc")
	}
}

func TestAttFinder_PagingAndEscCancelScan(t *testing.T) {
	m, _ := attFinderModel(t)
	openFinder(t, m)
	f := m.attFinder
	// PgDn/Home/End reach the ends of a three-row list.
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyPgDown})
	if f.cursor != 2 {
		t.Errorf("PgDn: cursor %d", f.cursor)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyHome})
	if f.cursor != 0 {
		t.Errorf("Home: cursor %d", f.cursor)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if f.cursor != 2 {
		t.Errorf("End: cursor %d", f.cursor)
	}
	// A scan under its busy notice is cancelled by Esc at the notice,
	// leaving the finder open (the conversation build's path).
	_, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	m.showLoad = loadAttFinderScan
	if !m.attFinderBusy() {
		t.Fatal("finder not busy under its notice")
	}
	press(m, "esc")
	if m.showLoad != "" {
		t.Errorf("Esc over the scan notice left %q", m.showLoad)
	}
	if m.attFinder == nil || !m.attFinder.open {
		t.Fatal("cancelling the scan closed the finder")
	}
	if m.attFinderBusy() {
		t.Fatal("cancelled scan still busy")
	}
}

func TestAttFinder_EmptyFolder(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: acct}
	cfg.SelectedAccount = "finder"
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	m.width, m.height = 100, 30
	m.currentF = "INBOX"
	openFinder(t, m)
	if len(m.attFinder.visible()) != 0 {
		t.Fatalf("empty folder found %v", attNames(m.attFinder.visible()))
	}
	for _, k := range []string{"j", "k", "enter", "s", "o", "r", "f"} {
		press(m, k)
		if problems := m.stateProblems(); len(problems) > 0 {
			t.Fatalf("key %q left %v", k, problems)
		}
	}
	if !strings.Contains(m.View(), "No attachments") {
		t.Errorf("empty finder does not say so:\n%s", m.View())
	}
	press(m, "esc")
	if m.attFinder != nil {
		t.Fatal("Esc did not close the empty finder")
	}
}

func TestAttFinder_ScanStopsAtTheLimit(t *testing.T) {
	// A message with three attachments, scanned under a lowered limit: the
	// scan stops and says so, rather than listing them all.
	m, acct := attFinderModel(t)
	b64 := base64.StdEncoding.EncodeToString([]byte("x"))
	raw := []byte("Message-ID: <many@finder.example>\r\nFrom: S <s@finder.example>\r\n" +
		"Date: Mon, 02 Jan 2023 10:00:00 +0000\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=B\r\n\r\n--B\r\nContent-Type: text/plain\r\n\r\nb\r\n" +
		strings.Repeat("--B\r\nContent-Type: text/plain\r\nContent-Disposition: attachment; filename=f.txt\r\nContent-Transfer-Encoding: base64\r\n\r\n"+b64+"\r\n", 3) +
		"--B--\r\n")
	if err := msg.Store(acct, "msg-many", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, "INBOX", []email.ID{"msg-many"}); err != nil {
		t.Fatal(err)
	}
	defer func(prev int) { attFinderLimit = prev }(attFinderLimit)
	attFinderLimit = 2
	m.loadCachedEmailsForFolder("INBOX")
	openFinder(t, m)
	if len(m.attFinder.visible()) != 2 {
		t.Fatalf("limited scan found %d attachments, want 2", len(m.attFinder.visible()))
	}
	if !m.attFinder.truncated {
		t.Fatal("limited scan did not say it stopped")
	}
	if !strings.Contains(m.View(), "stopped at 2 attachments") {
		t.Errorf("header does not name the limit:\n%s", m.View())
	}
}
