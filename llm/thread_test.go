package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
)

// threadServer is a fake LLM endpoint recording its requests and
// answering every one with content.
type threadServer struct {
	server  *httptest.Server
	hits    atomic.Int32
	lastReq atomic.Value // chatCompletionRequest
}

func newThreadServer(t *testing.T, content string) *threadServer {
	t.Helper()
	ts := &threadServer{}
	ts.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ts.hits.Add(1)
		var req chatCompletionRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			ts.lastReq.Store(req)
		}
		resp := chatCompletionResponse{}
		resp.Choices = make([]struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		}, 1)
		resp.Choices[0].Message.Role = "assistant"
		resp.Choices[0].Message.Content = content
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(ts.server.Close)
	return ts
}

func (ts *threadServer) userText() string {
	req, ok := ts.lastReq.Load().(chatCompletionRequest)
	if !ok || len(req.Messages) < 2 {
		return ""
	}
	return req.Messages[1].Content
}

func threadCfg(ts *threadServer) cfg_g.LLMConfig {
	return cfg_g.LLMConfig{Endpoint: ts.server.URL, APIKey: "sk-test"}
}

func bigThread(n int) []ThreadMessage {
	msgs := make([]ThreadMessage, n)
	for i := range msgs {
		msgs[i] = ThreadMessage{
			From: "alice@example.com",
			Date: "Thu, 1 Jan 2026 09:00:00 +0000",
			Body: strings.Repeat("x", 20000) + " marker-" + string(rune('a'+i)) + "\n",
		}
	}
	return msgs
}

// Trimming drops the oldest messages first and says so to the model
// and to the reader: five messages of 20k characters fit the 60k
// budget only at their newest two.
func TestSummarizeThreadTrimsOldestKeepsNewest(t *testing.T) {
	ts := newThreadServer(t, "**TL;DR**: The newest word wins.")
	summary, err := SummarizeThread(context.Background(), threadCfg(ts), bigThread(5))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "covers the last 2 of 5 messages") {
		t.Errorf("summary does not tell the reader what it covers:\n%s", summary)
	}
	user := ts.userText()
	if !strings.Contains(user, "marker-e") || !strings.Contains(user, "marker-d") {
		t.Errorf("request lost the newest messages:\n%.200s", user)
	}
	if strings.Contains(user, "marker-a") || strings.Contains(user, "marker-b") || strings.Contains(user, "marker-c") {
		t.Errorf("request kept an oldest message the budget dropped")
	}
	if !strings.Contains(user, "covers the last 2 of 5 messages") {
		t.Errorf("request does not tell the model the thread was trimmed")
	}
	if !strings.Contains(user, "From: alice@example.com") || !strings.Contains(user, "Date: Thu, 1 Jan 2026") {
		t.Errorf("request lacks the per-message From/Date lines")
	}
}

func TestSummarizeThreadSmallThreadUntrimmed(t *testing.T) {
	ts := newThreadServer(t, "**TL;DR**: Short.")
	msgs := []ThreadMessage{
		{From: "a@example.com", Date: "d1", Body: "first own text"},
		{From: "b@example.com", Date: "d2", Body: "second own text"},
	}
	summary, err := SummarizeThread(context.Background(), threadCfg(ts), msgs)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(summary, "covers the last") {
		t.Errorf("an untrimmed summary claims a trim:\n%s", summary)
	}
	user := ts.userText()
	first, second := strings.Index(user, "first own text"), strings.Index(user, "second own text")
	if first < 0 || second < 0 || first > second {
		t.Errorf("messages are not oldest first in the request:\n%s", user)
	}
}

func TestDraftReplySendsThreadAndInstruction(t *testing.T) {
	ts := newThreadServer(t, "No, but Tuesday works.")
	msgs := []ThreadMessage{{From: "a@example.com", Date: "d1", Body: "Can you meet Monday?"}}
	draft, err := DraftReply(context.Background(), threadCfg(ts), msgs, "decline politely, propose Tuesday")
	if err != nil {
		t.Fatal(err)
	}
	if draft != "No, but Tuesday works." {
		t.Errorf("draft = %q", draft)
	}
	user := ts.userText()
	if !strings.Contains(user, "Can you meet Monday?") || !strings.Contains(user, "decline politely, propose Tuesday") {
		t.Errorf("request lacks the thread or the instruction:\n%s", user)
	}
}

// An empty instruction or an empty thread is refused before the
// endpoint is contacted.
func TestThreadRequestsRefuseEmptyInputs(t *testing.T) {
	ts := newThreadServer(t, "unused")
	cfg := threadCfg(ts)
	msgs := []ThreadMessage{{From: "a@example.com", Body: "hi"}}
	if _, err := DraftReply(context.Background(), cfg, msgs, "  "); err == nil {
		t.Error("DraftReply with no instruction: want an error")
	}
	if _, err := DraftReply(context.Background(), cfg, nil, "be brief"); err == nil {
		t.Error("DraftReply with no thread: want an error")
	}
	if _, err := SummarizeThread(context.Background(), cfg, nil); err == nil {
		t.Error("SummarizeThread with no messages: want an error")
	}
	if ts.hits.Load() != 0 {
		t.Errorf("endpoint contacted %d times for refused requests", ts.hits.Load())
	}
}

// formatThreadForModel keeps the newest messages and at least one.
func TestFormatThreadForModelKeepsNewest(t *testing.T) {
	msgs := []ThreadMessage{
		{From: "a@x", Date: "d", Body: strings.Repeat("a", 100) + " oldest"},
		{From: "a@x", Date: "d", Body: strings.Repeat("b", 100) + " middle"},
		{From: "a@x", Date: "d", Body: strings.Repeat("c", 100) + " newest"},
	}
	limit := len(formatThread(msgs[2:], 2))
	text, kept, total := formatThreadForModel(msgs, limit)
	if kept != 1 || total != 3 {
		t.Fatalf("kept %d of %d, want 1 of 3", kept, total)
	}
	if !strings.Contains(text, "newest") || strings.Contains(text, "oldest") || strings.Contains(text, "middle") {
		t.Errorf("trimmed text = %.120s", text)
	}
	text, kept, total = formatThreadForModel(msgs, 10)
	if kept != 1 || total != 3 || len(text) > 10 {
		t.Errorf("a tiny budget: kept %d of %d, %d bytes; want the last message, truncated", kept, total, len(text))
	}
}
