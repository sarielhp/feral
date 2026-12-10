package tui

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// A partial approve moves the newer message and leaves the older one
// waiting. The remaining group's representative (the message B acts on)
// and newest subject must describe the message still in the group, not
// the one that already moved to the inbox.
func TestScreener_PartialApproveRecomputesRepresentative(t *testing.T) {
	m, mock, _ := screenerFixture(t)
	mock.FailOn = map[string]error{"MoveEmail": &mailclient.PartialMoveError{
		Failed: []email.ID{"scr1"}, Err: errors.New("server refused scr1")}}
	openScreenerView(t, m)
	screenerKeys(m, "y") // alice: scr2 (newest) moves, scr1 (older) is refused

	if len(m.screener.groups) == 0 {
		t.Fatal("no groups left after the partial approve")
	}
	g := m.screener.groups[0]
	if g.addr != "alice@new.example" {
		t.Fatalf("first group = %q, want alice@new.example", g.addr)
	}
	if len(g.ids) != 1 || g.ids[0] != "scr1" {
		t.Fatalf("alice group ids = %v, want only the refused scr1", g.ids)
	}
	if g.repID != "scr1" {
		t.Errorf("repID = %q, want scr1, the remaining message B would act on", g.repID)
	}
	if g.newestSubject != "First hello" {
		t.Errorf("newestSubject = %q, want %q (scr1's subject)", g.newestSubject, "First hello")
	}
	screenerKeys(m, "B")
	if m.blockMessageID != "scr1" {
		t.Errorf("B would block message %q, want scr1, the message still waiting in Screener", m.blockMessageID)
	}
}
