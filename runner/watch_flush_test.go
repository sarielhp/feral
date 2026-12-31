package runner

import (
	"context"
	"errors"
	"testing"

	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
)

// The watcher threw away what a flush said about each message, so a queued one
// that could never be sent failed in silence on every poll.
func TestWatchReportsAQueuedMessageItCannotSendOnce(t *testing.T) {
	rep := &notifyRecordingReporter{}
	f := flushFailures{}
	fail := func(why string) []outbox.FlushResult {
		return []outbox.FlushResult{{ID: "1", Account: "work", Subject: "Hi", Err: why}}
	}
	f.report(rep, fail("no such account"))
	f.report(rep, fail("no such account"))
	if n := len(rep.lines); n != 1 {
		t.Fatalf("%d warnings after two polls, want 1", n)
	}
	f.report(rep, fail("quota"))
	f.report(rep, []outbox.FlushResult{{ID: "2", Held: true, Err: "timeout"}, {ID: "1", Success: true}})
	if n := len(rep.lines); n != 2 {
		t.Errorf("%d warnings, want one more for the new reason", n)
	}
}

func TestOutcomeUnknownIsNotForRefusals(t *testing.T) {
	if !mailclient.OutcomeUnknown(context.DeadlineExceeded) || mailclient.OutcomeUnknown(errors.New("403")) {
		t.Error("a timeout may have happened; an answered refusal did not")
	}
}
