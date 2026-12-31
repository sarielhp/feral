package watcher

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/inboxage"
	"github.com/sarielhp/feral/mailclient"
)

type recordedAlert struct{ title, body string }

// relayDeps is testDeps for one relay account, with alerts captured.
func relayDeps(t *testing.T, client *mailclient.MockMailClient, rep *recordingReporter, alerts *[]recordedAlert) Deps {
	t.Helper()
	deps := testDeps(t, client, rep)
	deps.Config.Accounts = []cfg_acc.AccountConfig{{Name: "relay", Type: "gmail", InboxMaxAge: "15m"}}
	deps.Alert = func(title, body string) error {
		*alerts = append(*alerts, recordedAlert{title, body})
		return nil
	}
	deps.relays = &relayTracker{alerted: map[string]time.Time{}, badSince: map[string]time.Time{}}
	return deps
}

func pollRelay(t *testing.T, deps Deps, rep *recordingReporter, at time.Time) {
	t.Helper()
	notifier := &fakeNotifier{}
	err := pollOnce(context.Background(), deps, Options{}.normalized(), rep, notifier, deps.Config.Accounts,
		func() time.Time { return at })
	if err != nil {
		t.Fatalf("a relay check must not fail the poll: %v", err)
	}
	if notifier.calls != 0 {
		t.Errorf("a relay's mail was announced as new mail: %+v", notifier.got)
	}
}

// A relay is checked for mail left in its inbox, alerted only once it has
// stayed stale for inboxage.AlertGrace, reminded only after relayReminder,
// and reported again when it drains -- and its passing mail is never
// announced as new mail.
func TestRelayAlertsOnceThenReminds(t *testing.T) {
	now := fixedNow()
	stuck := mailclient.InboxEntry{ID: "a", Received: now.Add(-20 * time.Minute), Subject: "stuck"}
	client := &mailclient.MockMailClient{InboxIDs: []email.ID{"a"}, InboxEntries: []mailclient.InboxEntry{stuck}}
	rep := &recordingReporter{}
	var alerts []recordedAlert
	deps := relayDeps(t, client, rep, &alerts)

	pollRelay(t, deps, rep, now)
	pollRelay(t, deps, rep, now.Add(10*time.Minute))
	pollRelay(t, deps, rep, now.Add(inboxage.AlertGrace-time.Minute))
	if len(alerts) != 0 || rep.has("warn:") {
		t.Fatalf("stale relay inside the grace: alerts=%+v log=%v", alerts, rep.lines)
	}
	pollRelay(t, deps, rep, now.Add(inboxage.AlertGrace))
	if len(alerts) != 1 || !rep.has("at least 50m old") {
		t.Fatalf("stale relay: alerts=%+v log=%v", alerts, rep.lines)
	}
	pollRelay(t, deps, rep, now.Add(inboxage.AlertGrace+15*time.Minute))
	if len(alerts) != 1 {
		t.Errorf("still stale before a reminder is due: want no second alert, got %d", len(alerts))
	}
	pollRelay(t, deps, rep, now.Add(inboxage.AlertGrace+relayReminder))
	if len(alerts) != 2 {
		t.Errorf("still stale after %s: want a reminder, got %d alert(s)", relayReminder, len(alerts))
	}

	client.InboxEntries = nil
	pollRelay(t, deps, rep, now.Add(inboxage.AlertGrace+relayReminder+time.Minute))
	if !rep.has("inbox drained") {
		t.Errorf("a drained relay is not reported: %v", rep.lines)
	}
	if len(alerts) != 2 {
		t.Errorf("draining must not raise an alert, got %d", len(alerts))
	}
}

// A relay that cannot be checked -- its own sign-in expired -- is alerted
// after the same grace as a stale one, not mistaken for a drained one, and
// its client is rebuilt next time.
func TestRelayThatCannotBeCheckedIsAlerted(t *testing.T) {
	client := &mailclient.MockMailClient{FailOn: map[string]error{
		"InboxMessageBefore": mailclient.ErrInteractiveAuthRequired,
	}}
	rep := &recordingReporter{}
	var alerts []recordedAlert
	deps := relayDeps(t, client, rep, &alerts)
	built := 0
	deps.ClientFor = func(cfg_acc.AccountConfig) (mailclient.Reader, error) {
		built++
		return client, nil
	}
	deps.clients = &clientCache{clients: map[string]mailclient.Reader{}}

	pollRelay(t, deps, rep, fixedNow())
	pollRelay(t, deps, rep, fixedNow().Add(10*time.Minute))
	if len(alerts) != 0 || rep.has("warn:") {
		t.Fatalf("an uncheckable relay inside the grace: alerts=%+v log=%v", alerts, rep.lines)
	}
	pollRelay(t, deps, rep, fixedNow().Add(inboxage.AlertGrace))
	if len(alerts) != 1 || !rep.has("cannot check") {
		t.Errorf("an uncheckable relay: alerts=%+v log=%v", alerts, rep.lines)
	}
	if built != 3 {
		t.Errorf("a failed client must be rebuilt on the next poll: built %d time(s)", built)
	}
}

func TestRelayAlertFailureIsLogged(t *testing.T) {
	now := fixedNow()
	client := &mailclient.MockMailClient{InboxEntries: []mailclient.InboxEntry{{ID: "a", Received: now.Add(-time.Hour)}}}
	rep := &recordingReporter{}
	var alerts []recordedAlert
	deps := relayDeps(t, client, rep, &alerts)
	deps.Alert = func(string, string) error { return errors.New("no notify-send") }
	pollRelay(t, deps, rep, now)
	if len(rep.lines) != 0 {
		t.Fatalf("a stale relay inside the grace must say nothing: %v", rep.lines)
	}
	pollRelay(t, deps, rep, now.Add(inboxage.AlertGrace))
	if !rep.has("desktop notification failed") {
		t.Errorf("a failed alert must be logged: %v", rep.lines)
	}
}

// An OK check inside the grace resets the clock: a relay that goes wrong
// again must stay wrong for a whole grace from the new run's first bad
// check, and the OK itself says nothing because it was never announced.
func TestRelayGraceRestartsWhenDrained(t *testing.T) {
	now := fixedNow()
	stuck := mailclient.InboxEntry{ID: "a", Received: now.Add(-20 * time.Minute), Subject: "stuck"}
	client := &mailclient.MockMailClient{InboxEntries: []mailclient.InboxEntry{stuck}}
	rep := &recordingReporter{}
	var alerts []recordedAlert
	deps := relayDeps(t, client, rep, &alerts)

	pollRelay(t, deps, rep, now)
	client.InboxEntries = nil
	pollRelay(t, deps, rep, now.Add(20*time.Minute))
	if len(alerts) != 0 || rep.has("warn:") || rep.has("inbox drained") {
		t.Fatalf("a drained relay that was never announced: alerts=%+v log=%v", alerts, rep.lines)
	}
	client.InboxEntries = []mailclient.InboxEntry{stuck}
	pollRelay(t, deps, rep, now.Add(25*time.Minute))
	pollRelay(t, deps, rep, now.Add(50*time.Minute))
	if len(alerts) != 0 || rep.has("warn:") {
		t.Fatalf("the grace must restart at the new run: alerts=%+v log=%v", alerts, rep.lines)
	}
	pollRelay(t, deps, rep, now.Add(55*time.Minute))
	if len(alerts) != 1 || !rep.has("warn:") {
		t.Errorf("stale for a whole grace after restarting: alerts=%+v log=%v", alerts, rep.lines)
	}
}
