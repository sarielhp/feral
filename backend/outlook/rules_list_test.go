package outlook

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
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

// CheckAndApplyRules files a message by its List-Id: the listed message is
// moved and leaves the remaining set, over the fake Graph transport.
func TestCheckAndApplyRulesByList(t *testing.T) {
	ft := &backendtest.FaultTransport{}
	c, wire := faultClient(t, ft, 5*time.Second)
	rep := &bufferReporter{}
	c.rep = rep
	raw := "From: Dev <dev@example.com>\r\nSubject: build\r\nList-Id: Developers <dev.lists.example.org>\r\n\r\nbody\r\n"
	if err := msg.Store(c.config.AccountCache, "m1", []byte(raw), time.Now()); err != nil {
		t.Fatal(err)
	}
	c.config.Policy.Rules = []cfg_acc.Rule{{List: "dev.lists.example.org", Label: "Archive"}}
	remaining, err := c.CheckAndApplyRules([]email.ID{"m1"}, inbox, "")
	if err != nil {
		t.Fatalf("CheckAndApplyRules: %v", err)
	}
	if len(remaining) != 0 {
		t.Fatalf("remaining = %v, want the listed message filed away", remaining)
	}
	wire.mu.Lock()
	moves := wire.sent["POST /v1.0/me/messages/m1/move"]
	wire.mu.Unlock()
	if moves != 1 {
		t.Fatalf("move requests = %d, want one move of m1", moves)
	}
}

// The Outlook exporter posts no Graph rule for a list rule, however many
// there are, and says so once. They stay feral's to apply.
func TestExportRulesSkipsListRules(t *testing.T) {
	ft := &backendtest.FaultTransport{}
	c, wire := faultClient(t, ft, 5*time.Second)
	rep := &bufferReporter{}
	c.rep = rep
	listRules := []cfg_acc.Rule{
		{List: "dev.lists.example.org", Label: "Archive"},
		{List: "ops.lists.example.org", Label: "Inbox"},
	}
	c.config = &cfg_g.Config{Policy: cfg_g.Policy{Rules: listRules}}
	ft.Next = routeGraph(graphRoute{route: "GET /messagerules", code: http.StatusOK, body: `{"value":[]}`})
	if err := c.ExportRules(); err != nil {
		t.Fatalf("ExportRules: %v", err)
	}
	wire.mu.Lock()
	posts := wire.sent["POST /v1.0/me/mailFolders/inbox/messagerules"]
	wire.mu.Unlock()
	if posts != 0 {
		t.Fatalf("rule creation requests = %d, want none for list rules", posts)
	}
	if n := strings.Count(rep.text.String(), "list rules are applied by feral, not exported to the server"); n != 1 {
		t.Fatalf("list-skip note reported %d times:\n%s", n, rep.text.String())
	}
	for _, r := range c.config.Rules {
		if r.Exported {
			t.Fatalf("list rule marked exported: %+v", r)
		}
	}
}
