package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/related"
	"github.com/sarielhp/feral/terminal"
)

// countingLLM is a fake LLM endpoint that records how often it was
// asked and what the last request's user text was.
type countingLLM struct {
	server *httptest.Server
	hits   atomic.Int32
	mu     sync.Mutex
	last   string
}

func newCountingLLM(t *testing.T, content string) *countingLLM {
	t.Helper()
	c := &countingLLM{}
	c.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.hits.Add(1)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil && len(req.Messages) == 2 {
			c.mu.Lock()
			c.last = req.Messages[1].Content
			c.mu.Unlock()
		}
		resp := map[string]interface{}{"choices": []map[string]interface{}{
			{"message": map[string]string{"role": "assistant", "content": content}},
		}}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(c.server.Close)
	return c
}

func (c *countingLLM) userText() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// threadRaw is one thread message: its own text, then a quoted
// original a prompt must not re-read.
func threadRaw(id, messageID, refs, own string, date time.Time) []byte {
	head := fmt.Sprintf("Message-ID: <%s@x>\r\nDate: %s\r\nFrom: Alice <alice@example.com>\r\nTo: me@example.com\r\nSubject: hi\r\n",
		messageID, date.Format(time.RFC1123Z))
	if refs != "" {
		head += "References: <" + refs + "@x>\r\nIn-Reply-To: <" + refs + "@x>\r\n"
	}
	body := own + "\n\nOn Thu, 1 Jan 2026 09:00:00 +0000, Alice <alice@example.com> wrote:\n> quoted-original-" + id + "\n"
	return []byte(head + "\r\n" + body)
}

var llmThreadBase = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

// llmThreadFixture is a session whose cache holds the thread
// a -> b -> c, each with quoted text under its own, plus an LLM
// endpoint answering content. mutate runs on the config before the
// model is built.
func llmThreadFixture(t *testing.T, content string, mutate func(*cfg_g.Config)) (*tuiModel, cachedir.Account, *countingLLM, map[email.ID][]byte) {
	t.Helper()
	srv := newCountingLLM(t, content)
	acc := cachedir.At(t.TempDir())
	raws := map[email.ID][]byte{}
	specs := []struct {
		id, refs, own string
		at            time.Time
	}{
		{"a", "", "own-text-a", llmThreadBase},
		{"b", "a", "own-text-b", llmThreadBase.Add(time.Hour)},
		{"c", "b", "own-text-c", llmThreadBase.Add(2 * time.Hour)},
	}
	for _, spec := range specs {
		raws[email.ID(spec.id)] = threadRaw(spec.id, spec.id, spec.refs, spec.own, spec.at)
	}
	storeThreadRaws(t, acc, llmThreadBase, raws)
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a", "b", "c"}); err != nil {
		t.Fatal(err)
	}
	writeLabelsCache(t, acc, `[{"Name":"INBOX","FullName":"INBOX"}]`)
	cfg := &cfg_g.Config{
		SelectedAccount: "Work",
		AccountCache:    acc,
		Accounts:        []cfg_acc.AccountConfig{{Name: "Work", Username: "me@example.com"}},
		LLM:             cfg_g.LLMConfig{Endpoint: srv.server.URL, APIKey: "sk-test"},
	}
	if mutate != nil {
		mutate(cfg)
	}
	mock := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX", RawMessages: raws}
	m := newTuiModel(mock, "INBOX", nil)
	m.width, m.height = 100, 40
	m.sortOption = SortDate
	m.rebuildVisibleEmails()
	return m, acc, srv, raws
}

// Ctrl+T summarizes the whole thread in the F4 pane: oldest first, own
// text only (the quoted originals never reach the model), and the
// answer is cached on disk, so asking again -- and asking after a
// new member joins -- behaves.
func TestThreadSummaryShowsPaneAndCachesByMemberSet(t *testing.T) {
	m, acc, srv, raws := llmThreadFixture(t, "**TL;DR**: The thread in brief.", nil)
	selectConversationRow(m, "b")

	cmd := press(m, "ctrl+t")
	if cmd == nil {
		t.Fatal("Ctrl+T must start a thread summary")
	}
	if m.showLoad != loadSummarizingThread {
		t.Fatalf("busy notice = %q, want %q", m.showLoad, loadSummarizingThread)
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Fatalf("state problems under the notice: %v", problems)
	}
	drain(t, m, cmd)
	if !m.showSummary || !strings.Contains(m.summaryContent, "The thread in brief") {
		t.Fatalf("pane shown %v, content %q", m.showSummary, m.summaryContent)
	}
	if !strings.Contains(m.View(), "EMAIL SUMMARY") {
		t.Error("the thread summary is not in the summary pane")
	}
	user := srv.userText()
	for _, want := range []string{"own-text-a", "own-text-b", "own-text-c", "From: Alice <alice@example.com>", "Date:"} {
		if !strings.Contains(user, want) {
			t.Errorf("request lacks %q:\n%s", want, truncateForTest(user, 300))
		}
	}
	if strings.Contains(user, "quoted-original") {
		t.Errorf("request re-reads the quoted originals:\n%s", truncateForTest(user, 300))
	}
	if !(strings.Index(user, "own-text-a") < strings.Index(user, "own-text-b") &&
		strings.Index(user, "own-text-b") < strings.Index(user, "own-text-c")) {
		t.Errorf("request is not oldest first:\n%s", truncateForTest(user, 300))
	}

	// Cached on disk: asking again sends nothing.
	press(m, "esc")
	selectConversationRow(m, "b")
	drain(t, m, press(m, "ctrl+t"))
	if srv.hits.Load() != 1 {
		t.Errorf("second ask hit the endpoint %d times, want the disk cache", srv.hits.Load())
	}
	if !m.showSummary {
		t.Fatal("the cached thread summary was not shown")
	}
	press(m, "esc")

	// A new member invalidates the cached summary.
	raws["d"] = threadRaw("d", "d", "c", "own-text-d", llmThreadBase.Add(3*time.Hour))
	m.client.(*mailclient.MockMailClient).RawMessages = raws
	if err := msg.Store(acc, "d", raws["d"], llmThreadBase.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	ids, err := folderindex.IDs(acc, "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acc, "INBOX", append(ids, "d")); err != nil {
		t.Fatal(err)
	}
	selectConversationRow(m, "b")
	drain(t, m, press(m, "ctrl+t"))
	if srv.hits.Load() != 2 {
		t.Errorf("a new member hit the endpoint %d times, want 2 (the old cache key must miss)", srv.hits.Load())
	}
	if !strings.Contains(srv.userText(), "own-text-d") {
		t.Errorf("the re-summarized thread lacks the new member:\n%s", truncateForTest(srv.userText(), 300))
	}
}

func truncateForTest(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Under --read-only nothing is sent and nothing is written; a
// summary already on disk is shown.
func TestThreadSummaryReadOnlySendsAndWritesNothing(t *testing.T) {
	m, acc, srv, _ := llmThreadFixture(t, "**TL;DR**: Should not be asked for.", func(c *cfg_g.Config) {
		c.ReadOnly = true
	})
	selectConversationRow(m, "b")
	drain(t, m, press(m, "ctrl+t"))
	if srv.hits.Load() != 0 {
		t.Errorf("endpoint asked %d times under --read-only", srv.hits.Load())
	}
	if m.showSummary {
		t.Error("a pane opened under --read-only with nothing cached")
	}
	if !strings.Contains(m.saveStatus, "--read-only sends nothing") {
		t.Errorf("status = %q, want it to say why not", m.saveStatus)
	}
	em := m.findEmailByID("b")
	res, err := related.Thread(context.Background(), related.NewCacheReader(acc), em, related.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := msg.ReadThreadSummary(acc, threadSummaryKey(em, res)); err == nil {
		t.Error("a thread summary was written under --read-only")
	}

	// Writable once: the summary lands on disk, then read-only shows it.
	m.Config().ReadOnly = false
	selectConversationRow(m, "b")
	drain(t, m, press(m, "ctrl+t"))
	if srv.hits.Load() != 1 || !m.showSummary {
		t.Fatalf("writable ask: hits %d, pane %v", srv.hits.Load(), m.showSummary)
	}
	press(m, "esc")
	m.Config().ReadOnly = true
	selectConversationRow(m, "b")
	drain(t, m, press(m, "ctrl+t"))
	if srv.hits.Load() != 1 {
		t.Errorf("read-only ask of a cached summary hit the endpoint (hits %d)", srv.hits.Load())
	}
	if !m.showSummary || !strings.Contains(m.summaryContent, "Should not be asked for") {
		t.Errorf("cached summary not shown under --read-only: pane %v content %q", m.showSummary, m.summaryContent)
	}
}

func TestThreadSummaryUnconfiguredRefuses(t *testing.T) {
	m, _, srv, _ := llmThreadFixture(t, "unused", func(c *cfg_g.Config) { c.LLM.Endpoint = "" })
	selectConversationRow(m, "b")
	if cmd := press(m, "ctrl+t"); cmd != nil {
		t.Fatal("Ctrl+T with no LLM configured must not start a request")
	}
	if !m.showError || m.err == nil || !strings.Contains(m.err.Error(), "LLM not configured") {
		t.Errorf("error = %v (shown %v), want the not-configured refusal", m.err, m.showError)
	}
	if m.showLoad != "" || srv.hits.Load() != 0 {
		t.Errorf("notice %q, hits %d; want neither", m.showLoad, srv.hits.Load())
	}
}

// Esc over the busy notice cancels the request; its late reply opens
// nothing.
func TestThreadSummaryEscCancels(t *testing.T) {
	m, _, _, _ := llmThreadFixture(t, "**TL;DR**: Late.", nil)
	selectConversationRow(m, "b")
	cmd := press(m, "ctrl+t")
	if cmd == nil || m.showLoad != loadSummarizingThread {
		t.Fatalf("cmd %v, notice %q; want a request under the notice", cmd != nil, m.showLoad)
	}
	press(m, "esc")
	if m.showLoad != "" || !strings.Contains(m.saveStatus, "cancel") {
		t.Errorf("after Esc: notice %q, status %q", m.showLoad, m.saveStatus)
	}
	m.Update(cmd())
	if m.showSummary {
		t.Error("the cancelled request's late reply opened the pane")
	}
	if problems := m.stateProblems(); len(problems) != 0 {
		t.Errorf("state problems after the late reply: %v", problems)
	}
}

// The pane fits at 60, 80 and 120 columns.
func TestThreadSummaryPaneFitsWidths(t *testing.T) {
	m, _, _, _ := llmThreadFixture(t, "**TL;DR**: Fits everywhere.", nil)
	selectConversationRow(m, "b")
	drain(t, m, press(m, "ctrl+t"))
	if !m.showSummary {
		t.Fatal("no summary pane to measure")
	}
	for _, w := range []int{60, 80, 120} {
		m.width, m.height = w, 24
		view := email.StripEscapeSequences(m.View())
		for _, line := range strings.Split(view, "\n") {
			if cells := terminal.Cells(line); cells > w {
				t.Errorf("width %d: line is %d cells: %q", w, cells, line)
			}
		}
	}
}

// The help index carries both new keys: Ctrl+T on the list and the
// open message, Ctrl+R in compose.
func TestThreadLLMHelpEntries(t *testing.T) {
	m, _, _, _ := llmThreadFixture(t, "unused", nil)
	found := map[string]bool{}
	for _, e := range m.helpEntries() {
		if e.action == "thread_summary" {
			found[e.screen] = true
		}
		if e.desc == "Draft a reply with the LLM" {
			found["Compose"] = true
		}
	}
	for _, screen := range []string{"Messages", "Reading", "Compose"} {
		if !found[screen] {
			t.Errorf("help has no LLM entry on %s", screen)
		}
	}
	if got := m.keys().Action(groupList, "ctrl+t"); got != "thread_summary" {
		t.Errorf("Ctrl+T on the list runs %q, want thread_summary", got)
	}
	if got := m.keys().Action(groupMessage, "ctrl+t"); got != "thread_summary" {
		t.Errorf("Ctrl+T in a message runs %q, want thread_summary", got)
	}
}
