package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// Enter in help search (F1 or Ctrl+P, typing "snooze") confirms
// instead of running H on the selected message at once: a one-line
// confirm names the key, the action and the message, only y runs
// it, and anything else cancels it inside help.
func TestHelpConfirm_SnoozeRunsOnlyOnY(t *testing.T) {
	m := twoMessageList(t)
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if !m.showHelp || !m.helpFind.typing {
		t.Fatal("Ctrl+P did not open help search")
	}
	typeText(m, "snooze")
	press(m, "enter")
	if m.inSnoozePrompt {
		t.Fatal("Enter ran snooze at once")
	}
	view := m.View()
	for _, want := range []string{
		"H = Hide (snooze) until a time -- y to run on: one", "y: yes · n/Esc: no",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("confirm lacks %q:\n%s", want, view)
		}
	}
	// Anything else cancels: x is spent on the confirm, help stays
	// open on the search, and no snooze prompt opens.
	press(m, "x")
	if !m.showHelp || m.helpConfirm != nil || m.inSnoozePrompt {
		t.Fatalf("x did not cancel the confirm inside help: help %v, prompt %v", m.showHelp, m.inSnoozePrompt)
	}
	if strings.Contains(m.View(), "y to run on:") {
		t.Errorf("cancelled confirm still shown:\n%s", m.View())
	}
	// Esc cancels the same way, without clearing the search or
	// closing help.
	press(m, "enter")
	press(m, "esc")
	if !m.showHelp || m.helpConfirm != nil || m.inSnoozePrompt || m.helpFind.text != "snooze" {
		t.Fatalf("Esc did not cancel only the confirm: help %v, prompt %v, search %q",
			m.showHelp, m.inSnoozePrompt, m.helpFind.text)
	}
	// And y runs it, through the same path H takes.
	press(m, "enter")
	press(m, "y")
	if m.showHelp {
		t.Fatal("help stayed open after y")
	}
	if !m.inSnoozePrompt {
		t.Fatal("y did not run snooze")
	}
}

// The confirm's subject is fitted: at 60 columns a long subject is
// cut with an ellipsis ahead of the shared hint, so the line itself and
// the screen both fit and the hint always shows.
func TestHelpConfirm_SubjectFittedAt60(t *testing.T) {
	m := twoMessageList(t)
	m.width = 60
	m.emails[0].Subject = "a subject far longer than the confirm line can hold at this width"
	m.rawEmails[0].Subject = m.emails[0].Subject
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	typeText(m, "snooze")
	press(m, "enter")
	view := m.View()
	// At 60 columns the full description cannot fit beside a
	// meaningful subject, so it shortens to its first word -- the
	// key, the run phrase, a fitted subject and the shared hint all stay.
	if !strings.Contains(view, "H = Hide -- y to run on: a subj") ||
		!strings.Contains(view, "y: yes · n/Esc: no") {
		t.Fatalf("confirm incomplete at 60 columns:\n%s", view)
	}
	if !strings.Contains(view, "…") {
		t.Errorf("long subject was not fitted with an ellipsis:\n%s", view)
	}
	helpLinesFitWidth(t, "confirm", 60, m.height, strings.Split(view, "\n"))
	press(m, "y")
	if !m.inSnoozePrompt {
		t.Fatal("y at 60 columns did not run snooze")
	}
}

// An action that needs no message runs from help search without the
// confirm: "saved searches" opens its view on Enter alone.
func TestHelpConfirm_ViewActionsRunWithoutConfirm(t *testing.T) {
	m := virtualBrowserFixture(t)
	press(m, "?")
	press(m, "/")
	typeText(m, "saved searches")
	press(m, "enter")
	if m.helpConfirm != nil {
		t.Fatal("a view action asked to confirm")
	}
	if m.showHelp {
		t.Fatal("help stayed open after opening a view")
	}
	if !m.virtualBrowserOpen {
		t.Fatal("Enter did not open the saved-searches view")
	}
}
