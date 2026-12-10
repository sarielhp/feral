package jmap

import (
	"testing"

	"git.sr.ht/~rockorager/go-jmap"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/report"
)

// errorCount is a reporter that counts what it was told went wrong.
type errorCount struct {
	report.Reporter
	errors int
}

func (e *errorCount) Errorf(string, ...any) { e.errors++ }

// methodErrorClient is a client of a fake server that answers Email/set --
// and, with query, Email/query -- with serverFail.
func methodErrorClient(t *testing.T, query bool) (*client, *fakeJMAP) {
	t.Helper()
	server := newFakeJMAP()
	server.methodError = "serverFail"
	if query {
		server.queryError = "serverFail"
	}
	return faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(backendtest.FaultNone)), server
}

// TestMethodError_RulesLinksAndPurges: the Email/set paths outside the
// mutators read only the per-ID refusals too, so a serverFail -- which names
// no ID -- passed as done: rule moves counted every message moved, an
// import's link to an existing copy reported it filed, the Spam purge said
// the folder was already empty, and deleting unsubscribed mail said nothing.
// The purge is driven batch by batch against the fake server only.
func TestMethodError_RulesLinksAndPurges(t *testing.T) {
	t.Run("rule moves count the chunk failed", func(t *testing.T) {
		c, server := methodErrorClient(t, false)
		failed := c.sendRulePatchBatches(map[jmap.ID]jmap.Patch{"m1": {"mailboxIds/mb-archive": true}})
		if !failed["m1"] || server.updated["m1"] != 0 {
			t.Errorf("failed set %v after serverFail; want m1 failed", failed)
		}
	})
	t.Run("linking an existing copy is an error", func(t *testing.T) {
		c, _ := methodErrorClient(t, false)
		id, err := c.linkExistingEmailToMailbox(newFakeJMAP().raw["m1"], "mb-archive")
		if err == nil {
			t.Errorf("link returned %q, nil after serverFail", id)
		}
	})
	t.Run("a failed lookup is not 'no such message'", func(t *testing.T) {
		c, _ := methodErrorClient(t, true)
		if id, err := c.linkExistingEmailToMailbox(newFakeJMAP().raw["m1"], "mb-archive"); err == nil {
			t.Errorf("link returned %q, nil after Email/query serverFail", id)
		}
	})
	t.Run("a purge batch is an error, not zero destroyed", func(t *testing.T) {
		c, server := methodErrorClient(t, false)
		n, err := c.destroySpamBatch([]jmap.ID{"m1", "m2"})
		if err == nil || n != 0 || len(server.destroyed) != 0 {
			t.Errorf("destroySpamBatch = %d, %v (server destroyed %v); want an error", n, err, server.destroyed)
		}
	})
	t.Run("deleting unsubscribed mail reports the failure", func(t *testing.T) {
		c, _ := methodErrorClient(t, false)
		rep := &errorCount{Reporter: report.Discard()}
		c.rep = rep
		c.deleteUnsubscribed([]string{"m1"}, true)
		if rep.errors == 0 {
			t.Error("deleteUnsubscribed reported nothing after serverFail")
		}
	})
}

// TestMethodError_ControlsSucceed: the same calls against a server that
// works, so the failures above come from the method error alone.
func TestMethodError_ControlsSucceed(t *testing.T) {
	server := newFakeJMAP()
	c := faultedClient(t, server, &backendtest.FaultTransport{}, clientTimeout(backendtest.FaultNone))
	if failed := c.sendRulePatchBatches(map[jmap.ID]jmap.Patch{"m1": {"mailboxIds/mb-archive": true}}); len(failed) != 0 {
		t.Errorf("rule move failed %v", failed)
	}
	if id, err := c.linkExistingEmailToMailbox(server.raw["m1"], "mb-archive"); err != nil || id == "" {
		t.Errorf("link = %q, %v", id, err)
	}
	if n, err := c.destroySpamBatch([]jmap.ID{"m1", "m2"}); err != nil || n != 2 {
		t.Errorf("destroySpamBatch = %d, %v", n, err)
	}
	rep := &errorCount{Reporter: report.Discard()}
	c.rep = rep
	c.deleteUnsubscribed([]string{"m1"}, true)
	if rep.errors != 0 {
		t.Errorf("deleteUnsubscribed reported %d errors against a working server", rep.errors)
	}
}
