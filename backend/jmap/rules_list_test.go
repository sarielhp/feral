package jmap

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
)

type bufferReporter struct{ text strings.Builder }

func (r *bufferReporter) Infof(f string, a ...any)    { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Successf(f string, a ...any) { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Warnf(f string, a ...any)    { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Errorf(f string, a ...any)   { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Printf(f string, a ...any)   { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Progress(int, int, string)   {}

// loadCandidates is CheckAndApplyRules' matching half: a list rule matches
// the cached message from its list, and no other.
func TestLoadCandidatesByList(t *testing.T) {
	acct := cachedir.At(t.TempDir())
	raws := map[email.ID]string{
		"listed": "From: Dev <dev@example.com>\r\nSubject: build\r\nList-Id: Developers <dev.lists.example.org>\r\n\r\nbody\r\n",
		"plain":  "From: Dev <dev@example.com>\r\nSubject: build\r\n\r\nbody\r\n",
	}
	for id, raw := range raws {
		if err := msg.Store(acct, id, []byte(raw), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	c := &client{config: &cfg_g.Config{
		AccountCache: acct,
		Policy:       cfg_g.Policy{Rules: []cfg_acc.Rule{{List: "dev.lists.example.org", Label: "Lists/Dev"}}},
	}}
	candidates, matched, remaining := c.loadCandidates([]email.ID{"listed", "plain"})
	if len(matched) != 1 || matched[0] != "listed" {
		t.Fatalf("matched = %v, want only the listed message", matched)
	}
	if len(remaining) != 1 || remaining[0] != "plain" {
		t.Fatalf("remaining = %v, want the plain message left", remaining)
	}
	if got := candidates["listed"].rule; got.List != "dev.lists.example.org" || got.Label != "Lists/Dev" {
		t.Fatalf("candidate rule = %+v, want the list rule", got)
	}
}

// JMAP has no server filters to export to, and a list rule is feral's to
// apply locally in any case: selection leaves it — and its unexported mark —
// alone, and says so once however many list rules there are.
func TestSelectJMAPRulesToExportSkipsListRules(t *testing.T) {
	rep := &bufferReporter{}
	rules := []cfg_acc.Rule{
		{List: "dev.lists.example.org", Label: "Lists/Dev"},
		{List: "ops.lists.example.org", Label: "Lists/Ops"},
		{Sender: "alice@example.com", Label: "Alice"},
	}
	selected := selectJMAPRulesToExport(rep, rules, false, "Home")
	if len(selected) != 1 || selected[0].Sender != "alice@example.com" {
		t.Fatalf("selected = %+v, want only the sender rule", selected)
	}
	if n := strings.Count(rep.text.String(), "list rules are applied by feral, not exported to the server"); n != 1 {
		t.Fatalf("list-skip note reported %d times:\n%s", n, rep.text.String())
	}
	markRulesExported(rules)
	for _, r := range rules[:2] {
		if r.Exported {
			t.Fatalf("list rule marked exported: %+v", r)
		}
	}
	if !rules[2].Exported {
		t.Fatal("the sender rule was not marked exported")
	}
}
