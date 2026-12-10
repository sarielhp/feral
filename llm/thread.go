package llm

import (
	"context"
	"fmt"
	"strings"

	"github.com/sarielhp/feral/cfg_g"
)

// Thread summary and reply draft: the two requests that read a whole
// thread instead of one message. Both go through complete, the one
// client the summary and subject paths already use, so neither builds
// a second way to talk to the endpoint.

// ThreadMessage is one message of a thread as a prompt reads it: who
// sent it, when, and its own text only -- the quoted original of a
// reply is dropped by the caller (email.SplitMessageAndQuotes), so a
// long thread does not spend its budget re-reading its own history.
type ThreadMessage struct {
	From string
	Date string
	Body string
}

const (
	threadSummarySystemPrompt = "You are an expert executive assistant.\n" +
		"Analyze the following email thread and return a concise summary matching this format:\n\n" +
		"**Urgency**: [High / Medium / Low] | **Reply Required**: [Yes / No]\n" +
		"**Deadlines**: (List any actionable deadlines with dates/times, or \"None\")\n\n" +
		"**TL;DR**: 1-2 sentence core overview.\n" +
		"**Action Items**: Tasks with assigned owners and deadlines (or \"None\").\n" +
		"**Key Dates & Locations**: Important events, syncs, or links (or \"None\")."

	replyDraftSystemPrompt = "You write email replies on behalf of the account owner.\n" +
		"Given an email thread and one instruction for the reply, write the reply the instruction asks for.\n" +
		"Reply with the body of the reply only: no subject line, no explanation, no quoted original."

	// replyDraftMaxTokens is the reply budget: a drafted reply is a
	// message, not a line, so it gets more than the summary's default
	// but still a bound a runaway reply cannot pass.
	replyDraftMaxTokens = 800
)

// SummarizeThread sends a thread (oldest first) to the model and
// returns its summary. When the thread does not fit the input budget
// the oldest messages are dropped first -- the newest end of a thread
// is where its open questions live -- and both the prompt and the
// returned summary say so: the summary leads with a line naming the
// last N of M messages it covers.
func SummarizeThread(ctx context.Context, cfg cfg_g.LLMConfig, msgs []ThreadMessage) (string, error) {
	if len(msgs) == 0 {
		return "", fmt.Errorf("no messages to summarize")
	}
	text, kept, total := formatThreadForModel(msgs, DefaultMaxInputChars)
	user := text
	if kept < total {
		user = omissionNote(kept, total) + "\n\n" + text
	}
	summary, err := complete(ctx, cfg, chatPrompt{System: threadSummarySystemPrompt, User: user})
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(summary) == "" {
		return "", fmt.Errorf("LLM returned an empty thread summary")
	}
	if kept < total {
		return fmt.Sprintf("Summary covers the last %d of %d messages.\n\n%s", kept, total, summary), nil
	}
	return summary, nil
}

// DraftReply sends a thread (oldest first, trimmed as SummarizeThread
// trims it) plus the owner's one-line instruction, and returns the
// reply the model wrote. The result is untrusted text beside the
// owner's own words: the caller sanitizes it and puts it in a draft
// for the owner to edit, never sends it.
func DraftReply(ctx context.Context, cfg cfg_g.LLMConfig, msgs []ThreadMessage, instruction string) (string, error) {
	if len(msgs) == 0 {
		return "", fmt.Errorf("no thread to reply to")
	}
	instruction = strings.TrimSpace(instruction)
	if instruction == "" {
		return "", fmt.Errorf("no instruction for the reply draft")
	}
	text, kept, total := formatThreadForModel(msgs, DefaultMaxInputChars)
	var user strings.Builder
	if kept < total {
		user.WriteString(omissionNote(kept, total))
		user.WriteString("\n\n")
	}
	user.WriteString(text)
	user.WriteString("\n\nInstruction for the reply: ")
	user.WriteString(instruction)
	raw, err := complete(ctx, cfg, chatPrompt{
		System:    replyDraftSystemPrompt,
		User:      user.String(),
		MaxTokens: replyDraftMaxTokens,
	})
	if err != nil {
		return "", err
	}
	draft := strings.TrimSpace(raw)
	if draft == "" {
		return "", fmt.Errorf("LLM returned an empty reply draft")
	}
	return draft, nil
}

// omissionNote is the line both the model and the reader are told when
// a thread was trimmed to the newest messages.
func omissionNote(kept, total int) string {
	return fmt.Sprintf("[%d earlier thread messages are omitted; this covers the last %d of %d messages.]", total-kept, kept, total)
}

// formatThreadForModel lays msgs out oldest first and, when that is
// wider than limit bytes, drops the oldest messages first until what
// remains fits. The last message is always kept: a thread that does
// not fit whole still starts from its newest message, truncated to
// the limit as SummarizeEmail truncates one long message. It returns
// the text and how many of the total messages it kept.
func formatThreadForModel(msgs []ThreadMessage, limit int) (string, int, int) {
	total := len(msgs)
	start := 0
	for start < total-1 && len(formatThread(msgs[start:], start)) > limit {
		start++
	}
	text := formatThread(msgs[start:], start)
	if limit > 0 && len(text) > limit {
		text = TruncateForModel(text, limit)
	}
	return text, total - start, total
}

// formatThread lays out msgs oldest first, each under its own From
// and Date lines. offset is the index of msgs[0] in the whole thread,
// so a trimmed thread keeps its messages' true places in it.
func formatThread(msgs []ThreadMessage, offset int) string {
	var sb strings.Builder
	for i, m := range msgs {
		if i > 0 {
			sb.WriteString("\n\n")
		}
		fmt.Fprintf(&sb, "--- Message %d of %d ---\nFrom: %s\nDate: %s\n\n%s",
			offset+i+1, offset+len(msgs), m.From, m.Date, strings.TrimRight(m.Body, "\n"))
	}
	return sb.String()
}
