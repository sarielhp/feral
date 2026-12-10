package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// runDetailBatch executes a command tree (a tea.Batch of loads) and
// collects the messages it produces, in the order given.
func runDetailBatch(t *testing.T, cmd tea.Cmd) []tea.Msg {
	t.Helper()
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, runDetailBatch(t, c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

// In triage a stale body load must not land over the message the cursor has
// moved on to: the body on screen is the message a decision key acts on
// (triageAfterReload's stated invariant). Skipping while the first message
// is still loading dispatches a second load; if the first load completes
// last, triage shows the first message's body over the second message's
// cursor, and a decision would act on the cursor's message unread.
func TestStaleDetailLoadDoesNotReplaceCurrentMessage(t *testing.T) {
	m, _ := triageTestModel(t, false)

	// Open triage and capture t1's load without applying it yet.
	cmd1 := press(m, "I")
	var staleDetail tea.Msg
	for _, msg := range runDetailBatch(t, cmd1) {
		if _, ok := msg.(detailMsg); ok {
			staleDetail = msg
		}
	}
	if staleDetail == nil {
		t.Fatal("opening triage dispatched no detail load")
	}

	// Skip to t2 and apply its load first (out-of-order completion, as
	// concurrent tea.Cmd goroutines can deliver).
	cmd2 := press(m, "n")
	for _, msg := range runDetailBatch(t, cmd2) {
		if _, ok := msg.(detailMsg); ok {
			drain(t, m, func() tea.Msg { return msg })
		}
	}
	if m.selectedID != "t2" || !strings.Contains(m.View(), "Body two.") {
		t.Fatalf("setup: selected %q, want t2 showing its body", m.selectedID)
	}

	// The stale t1 load lands now.
	drain(t, m, func() tea.Msg { return staleDetail })

	if m.selectedID != "t2" {
		t.Fatalf("selected = %q, want t2 (the load must not move the cursor)", m.selectedID)
	}
	if strings.Contains(m.View(), "Body one.") || !strings.Contains(m.View(), "Body two.") {
		t.Errorf("triage shows %q over cursor t2, want t2's body: a decision key would act on t2 while the person reads t1", m.detail)
	}
}
