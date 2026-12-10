package tui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/llm"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/related"
)

// The thread summary (the thread_summary action): the whole thread
// around the current message, summarized through the same LLM client
// and summary pane as F4's single-message summary. The thread is
// gathered with related.Thread -- the header closure V's conversation
// builds over the cache union the server's thread -- oldest first,
// each message's own text only, and cached on disk under a key made
// of the thread root and its sorted member IDs, where F4 caches its
// summaries: a new member is a new key, so a stale summary is never
// shown for a thread that has grown.

// loadSummarizingThread is the busy notice of a thread summary. It is
// not a fetch (see busyFetching), so the notice is modal and Esc
// cancels the request's context rather than merely hiding it.
const loadSummarizingThread = "Summarizing thread with local LLM... (Esc to cancel)"

// threadSummaryDoneMsg reports a finished thread summary. gen is the
// model's threadGen when the request started: a request Esc cancelled
// bumps the generation, so its late reply opens nothing. refusal
// carries a reason shown on the status line instead of the error
// banner (the --read-only case).
type threadSummaryDoneMsg struct {
	gen     uint64
	id      email.ID
	key     string
	from    string
	subject string
	date    string
	summary string
	refusal string
	err     error
}

// summarizeThread starts a thread summary for the current message.
// An unconfigured LLM refuses here, as F4 refuses, before anything is
// gathered; the --read-only refusal waits for the cache lookup inside
// the request, because a summary already on disk is shown there.
func (m *tuiModel) summarizeThread() (tea.Model, tea.Cmd) {
	id := m.currentEmailID()
	if id == "" {
		return m, nil
	}
	seed := m.findEmailByID(id)
	if seed == nil {
		return m, nil
	}
	client, cfg, err := m.seedAccount(seed)
	if err != nil {
		m.err = err
		m.showError = true
		return m, nil
	}
	if cfg == nil || cfg.AccountCache.IsZero() {
		m.saveStatus = "No account cache selected; the thread is built from the local cache"
		m.saveStatusTime = time.Now()
		return m, nil
	}
	if cfg.LLM.Endpoint == "" {
		m.err = fmt.Errorf("LLM not configured. Run 'tools/setup_local_llm' or 'feral config set llm_endpoint <url>'")
		m.showError = true
		return m, nil
	}
	if m.threadCancel != nil {
		return m, nil // a summary is already on screen under the busy notice
	}
	seedCopy := *seed
	meta := threadSummaryMeta{from: seed.FromRaw, subject: seed.Subject, date: seed.FormattedDate}
	m.threadGen++
	gen := m.threadGen
	ctx, cancel := context.WithTimeout(context.Background(), llmRequestTimeout)
	m.threadCancel = cancel
	m.showLoad = loadSummarizingThread
	m.showError = false
	m.err = nil
	readOnly := m.isAccountReadOnly() || mailclient.Refuses(client) || cfg.ReadOnly || m.accountRefusesChanges(seed.Account)
	return m, func() tea.Msg {
		return runThreadSummary(ctx, client, cfg, &seedCopy, meta, readOnly, gen)
	}
}

type threadSummaryMeta struct {
	from, subject, date string
}

// runThreadSummary gathers the thread, answers from the disk cache
// when it holds this member set, refuses under --read-only when it
// does not, and otherwise asks the model and caches what it answers.
// It runs on a tea.Cmd goroutine over only what it captured.
func runThreadSummary(ctx context.Context, client mailclient.MailClient, cfg *cfg_g.Config, seed *email.Email, meta threadSummaryMeta, readOnly bool, gen uint64) threadSummaryDoneMsg {
	done := threadSummaryDoneMsg{gen: gen, id: seed.ID, from: meta.from, subject: meta.subject, date: meta.date}
	res, err := buildThread(ctx, client, cfg, seed)
	if err != nil {
		done.err = err
		return done
	}
	done.key = threadSummaryKey(seed, res)
	if cached, readErr := msg.ReadThreadSummary(cfg.AccountCache, done.key); readErr == nil && strings.TrimSpace(cached) != "" {
		done.summary = cached
		return done
	}
	if readOnly {
		done.refusal = "No thread summary on disk, and --read-only sends nothing to the LLM"
		return done
	}
	msgs, err := threadBodies(ctx, client, res)
	if err != nil {
		done.err = err
		return done
	}
	summary, err := llm.SummarizeThread(ctx, cfg.LLM, msgs)
	if err != nil {
		done.err = err
		return done
	}
	_ = msg.StoreThreadSummary(cfg.AccountCache, done.key, summary)
	done.summary = summary
	return done
}

// handleThreadSummaryDone shows a finished summary in the same pane
// F4 uses, or says on the status line why there is none. A reply for
// a stale generation (Esc cancelled it) opens nothing.
func (m *tuiModel) handleThreadSummaryDone(msg threadSummaryDoneMsg) (tea.Model, tea.Cmd) {
	if msg.gen != m.threadGen {
		return m, nil
	}
	m.threadCancel = nil
	m.showLoad = ""
	if errors.Is(msg.err, context.Canceled) {
		m.saveStatus = "Thread summary cancelled."
		m.saveStatusTime = time.Now()
		return m, nil
	}
	if msg.err != nil {
		m.err = msg.err
		m.showError = true
		return m, nil
	}
	if msg.refusal != "" {
		m.saveStatus = msg.refusal
		m.saveStatusTime = time.Now()
		return m, nil
	}
	m.showSummary = true
	m.summaryContent = email.SanitizeText(msg.summary)
	m.summaryEmailID = msg.id
	m.summaryFrom = msg.from
	m.summarySubject = msg.subject
	m.summaryDate = msg.date
	m.setupSummaryViewport()
	return m, nil
}

// cancelThreadSummary abandons the request in flight: its context is
// cancelled, the generation moves on so the reply still to come opens
// nothing, and the status line says so.
func (m *tuiModel) cancelThreadSummary() {
	if m.threadCancel != nil {
		m.threadCancel()
		m.threadCancel = nil
	}
	m.threadGen++
	m.saveStatus = "Thread summary cancelled."
	m.saveStatusTime = time.Now()
}

// buildThread is the thread of seed, oldest first: related.Thread
// over the account cache, unioned with the server's candidates when
// client can ask for them -- the finder V uses, through the same
// decorated client the TUI is driving.
func buildThread(ctx context.Context, client mailclient.MailClient, cfg *cfg_g.Config, seed *email.Email) (related.Result, error) {
	opts := related.Options{OwnAddresses: cfg.OwnAddresses()}
	if finder, ok := client.(mailclient.ConversationFinder); ok {
		opts.Finder = finder
	}
	if accessor, ok := client.(mailclient.MessageAccessor); ok {
		opts.Accessor = accessor
	}
	return related.Thread(ctx, related.NewCacheReader(cfg.AccountCache), seed, opts)
}

// threadBodies reads each member of res through the accessor, oldest
// first as the result has them, keeping only each message's own text
// (email.SplitMessageAndQuotes: the quoted original is dropped).
// A member with no ID -- a seed carried as given, naming a message
// the cache does not hold -- has no body to read and is skipped.
func threadBodies(ctx context.Context, client mailclient.MailClient, res related.Result) ([]llm.ThreadMessage, error) {
	var out []llm.ThreadMessage
	for _, cm := range res.Messages {
		if cm.Email.ID == "" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lm, err := readMessageForLLMFrom(client, cm.Email.ID)
		if err != nil {
			return nil, err
		}
		own, _ := email.SplitMessageAndQuotes(lm.body)
		out = append(out, llm.ThreadMessage{From: lm.from, Date: lm.date, Body: own})
	}
	return out, nil
}

// threadSummaryKey is a thread summary's cache key: a hash of its
// thread root and its sorted member IDs. Sorting makes the key the
// member set's, not the order related happened to return, and any
// member joining or leaving makes a different key.
func threadSummaryKey(seed *email.Email, res related.Result) string {
	root := email.ThreadRoot(seed)
	if root == "" && len(res.Messages) > 0 {
		root = email.ThreadRoot(&res.Messages[0].Email)
	}
	if root == "" {
		root = email.HeaderID(seed.ID)
	}
	ids := make([]string, 0, len(res.IDs))
	for _, id := range res.IDs {
		ids = append(ids, string(id))
	}
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(string(root) + "\n" + strings.Join(ids, "\n")))
	return hex.EncodeToString(sum[:])
}

// llmRequestTimeout bounds one thread request (summary or draft);
// defined here so both requests in this feature share the bound.
const llmRequestTimeout = 60 * time.Second
