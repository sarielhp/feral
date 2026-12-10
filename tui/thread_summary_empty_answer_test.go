package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// When the model answers a trimmed thread summary with no text at all,
// that empty answer must not be turned into a cacheable "summary":
// SummarizeThread prefixes an omission line, and that line alone is
// then stored on disk as the thread's summary, so every later ask
// serves the omission line from cache and never asks again. (The
// sibling DraftReply refuses an empty answer outright.) Asking twice
// must ask the endpoint twice: nothing bogus was cached.
func TestEmptyThreadSummaryAnswerIsNotCached(t *testing.T) {
	srv := newCountingLLM(t, "   ") // the model answers with nothing
	acc := cachedir.At(t.TempDir())
	raws := map[email.ID][]byte{}
	specs := []struct{ id, refs string }{
		{"a", ""}, {"b", "a"}, {"c", "b"}, {"d", "c"}, {"e", "d"},
	}
	for i, spec := range specs {
		own := strings.Repeat("x", 20000) + " marker-" + spec.id
		raws[email.ID(spec.id)] = threadRaw(spec.id, spec.id, spec.refs, own,
			llmThreadBase.Add(time.Duration(i)*time.Hour))
	}
	storeThreadRaws(t, acc, llmThreadBase, raws)
	if err := folderindex.ReplaceAll(acc, "INBOX", []email.ID{"a", "b", "c", "d", "e"}); err != nil {
		t.Fatal(err)
	}
	writeLabelsCache(t, acc, `[{"Name":"INBOX","FullName":"INBOX"}]`)
	cfg := &cfg_g.Config{
		SelectedAccount: "Work",
		AccountCache:    acc,
		Accounts:        []cfg_acc.AccountConfig{{Name: "Work", Username: "me@example.com"}},
		LLM:             cfg_g.LLMConfig{Endpoint: srv.server.URL, APIKey: "sk-test"},
	}
	mock := &mailclient.MockMailClient{Cfg: cfg, InboxFolderVal: "INBOX", RawMessages: raws}
	m := newTuiModel(mock, "INBOX", nil)
	m.width, m.height = 100, 40
	m.sortOption = SortDate
	m.rebuildVisibleEmails()

	selectConversationRow(m, "e")
	drain(t, m, press(m, "ctrl+t"))
	if srv.hits.Load() != 1 {
		t.Fatalf("endpoint hits after first ask = %d, want 1", srv.hits.Load())
	}
	press(m, "esc")
	selectConversationRow(m, "e")
	drain(t, m, press(m, "ctrl+t"))
	if srv.hits.Load() != 2 {
		t.Errorf("endpoint hits after second ask = %d, want 2: the empty answer's omission line was cached as the thread summary and served without asking again (pane %q)", srv.hits.Load(), m.summaryContent)
	}
}
