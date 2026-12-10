package gmail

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
	"github.com/sarielhp/feral/report"
)

type bufferReporter struct{ text strings.Builder }

func (r *bufferReporter) Infof(f string, a ...any)    { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Successf(f string, a ...any) { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Warnf(f string, a ...any)    { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Errorf(f string, a ...any)   { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Printf(f string, a ...any)   { fmt.Fprintf(&r.text, f, a...) }
func (r *bufferReporter) Progress(int, int, string)   {}

// A list rule files a cached message by its List-Id, through the same
// matching CheckAndApplyRules applies locally. A message from another list,
// or with none, is left alone.
func TestMatchRulesForCachedMessagesByList(t *testing.T) {
	acct := cachedir.At(t.TempDir())
	raws := map[email.ID]string{
		"listed": "From: Dev <dev@example.com>\r\nSubject: build\r\nList-Id: Developers <dev.lists.example.org>\r\n\r\nbody\r\n",
		"other":  "From: Ops <ops@example.com>\r\nSubject: deploy\r\nList-Id: <ops.lists.example.org>\r\n\r\nbody\r\n",
		"plain":  "From: Dev <dev@example.com>\r\nSubject: build\r\n\r\nbody\r\n",
	}
	var ids []email.ID
	for id, raw := range raws {
		if err := msg.Store(acct, id, []byte(raw), time.Now()); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	wantRule := cfg_acc.Rule{List: "dev.lists.example.org", Label: "Lists/Dev"}
	config := &cfg_g.Config{
		AccountCache: acct,
		Policy:       cfg_g.Policy{Rules: []cfg_acc.Rule{wantRule}},
	}
	ruleMatches, matched := matchRulesForCachedMessages(report.Discard(), ids, config)
	if len(matched) != 1 || !matched["listed"] {
		t.Fatalf("matched = %v, want only the listed message", matched)
	}
	got := ruleMatches[wantRule]
	if len(got) != 1 || got[0] != "listed" {
		t.Fatalf("ruleMatches = %v, want the listed message under the list rule", ruleMatches)
	}
}

// The Gmail exporter never turns a list rule into a filter: it is skipped
// and stays unexported, whatever the server holds.
func TestExportSingleRuleSkipsListRule(t *testing.T) {
	rep := &bufferReporter{}
	config := &cfg_g.Config{}
	r := cfg_acc.Rule{List: "dev.lists.example.org", Label: "Lists/Dev"}
	created, skipped, err := exportSingleRule(rep, nil, config, &r, nil, nil, nil)
	if err != nil || created || !skipped {
		t.Fatalf("exportSingleRule = created=%v skipped=%v err=%v, want a skip", created, skipped, err)
	}
	if r.Exported {
		t.Fatal("a list rule was marked exported")
	}
	if findExistingRuleFilter(nil, r) != nil {
		t.Fatal("a list rule matched an existing Gmail filter")
	}
}
