package watcher

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
)

// A watcher run checks the follow-up reminders by its clock on every
// poll, the TUI's included, and reports a checker failure without
// stopping the poll.
func TestRunChecksFollowUpsByItsClock(t *testing.T) {
	client := newMock(nil, nil)
	deps := testDeps(t, client, &recordingReporter{})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var sawNow time.Time
	deps.FollowUp = func(_ context.Context, now time.Time) error {
		sawNow = now
		cancel() // one cycle is the test
		return fmt.Errorf("boom")
	}
	if err := Run(ctx, deps, Options{NoNotify: true, NoFlush: true}); err != nil {
		t.Fatal(err)
	}
	if !sawNow.Equal(fixedNow()) {
		t.Errorf("FollowUp saw %v; want the injected clock %v", sawNow, fixedNow())
	}
}

// Unlike waking, checking runs under --read-only and --dry-run: it is a
// read, and the checker behind it changes nothing there.
func TestCheckFollowUpsRunsReadOnly(t *testing.T) {
	rep := &recordingReporter{}
	calls := 0
	deps := Deps{FollowUp: func(context.Context, time.Time) error { calls++; return fmt.Errorf("boom") }}
	for _, cfg := range []*cfg_g.Config{{ReadOnly: true}, {DryRun: true}, {}} {
		deps.Config = cfg
		checkFollowUps(context.Background(), deps, rep, fixedNow)
	}
	if calls != 3 {
		t.Fatalf("FollowUp ran %d times; want it under every flag (a read)", calls)
	}
	if !rep.has("follow-up reminders: boom") {
		t.Errorf("report %v; want the failure named", rep.lines)
	}
}
