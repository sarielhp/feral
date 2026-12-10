package runner

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/report"
)

// A surfaced reminder sits in the account's "Awaiting reply" view. Forgetting
// the reminder drops its record; the view is rebuilt each poll from the
// reminders still unanswered, so after a forget and a poll the message must
// no longer be listed as awaiting a reply.
func TestFollowupForgetPrunesAwaitingView(t *testing.T) {
	config, client, root := followupFixture(t)
	svc := FollowupService{Rep: report.Discard(), Now: func() time.Time { return followupNow },
		ClientFor: func(cfg_acc.AccountConfig, *cfg_g.Config) (followup.CheckClient, error) {
			return client, nil
		}}
	if _, err := svc.Record(config, client, "mine-1", followupNow.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	checker := svc.checker(config, "")
	if _, err := checker.Due(context.Background(), followupNow.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	view, err := virtual.Load(config.AccountCache, followup.AwaitingView)
	if err != nil || len(view.MessageIDs) != 1 {
		t.Fatalf("precondition: awaiting view = %+v, %v; want the surfaced message", view, err)
	}

	if _, forgetErr := svc.Forget(config, []string{string(email.ComputeShortID("mine-1"))}); forgetErr != nil {
		t.Fatal(forgetErr)
	}
	if got := loadFollowups(t, root); len(got) != 0 {
		t.Fatalf("precondition: record = %+v; want the reminder forgotten", got)
	}
	if _, pollErr := checker.Due(context.Background(), followupNow.Add(3*time.Hour)); pollErr != nil {
		t.Fatal(pollErr)
	}

	view, err = virtual.Load(config.AccountCache, followup.AwaitingView)
	if err == nil && len(view.MessageIDs) != 0 {
		t.Errorf("awaiting view still lists %v after the reminder was forgotten and a poll ran; want it gone/empty", view.MessageIDs)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Errorf("awaiting view load err = %v", err)
	}
}
