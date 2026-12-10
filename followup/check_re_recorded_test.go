package followup

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/virtual"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// reRecordingClient re-records the reminder with a later Due the first
// time the checker reads the sent message's summary -- after Due loaded its
// snapshot, before settle writes. That is the interleaving RemoveIfDue
// already guards the reply path against ("a reminder re-recorded to a
// later time is not deleted by a checker that decided on the old one"): the
// no-reply path must not surface the re-recorded reminder either.
type reRecordingClient struct {
	*mailclient.MockMailClient
	root  string
	later Entry
	fired bool
}

func (c *reRecordingClient) GetMessageSummaryContext(ctx context.Context, id email.ID) (*email.Email, error) {
	if !c.fired && id == c.later.ID {
		c.fired = true
		if err := Put(c.root, c.later); err != nil {
			panic(err)
		}
	}
	return c.MockMailClient.GetMessageSummaryContext(ctx, id)
}

func TestDueDoesNotSurfaceReRecordedReminder(t *testing.T) {
	f := newThreadFixture(t)
	f.seed(t, f.sent)

	later := f.sent
	later.Due = f.sent.Due.Add(7 * 24 * time.Hour)
	later.Created = f.sent.Created.Add(time.Hour)

	wrapper := &reRecordingClient{MockMailClient: f.client, root: f.root, later: later}
	checker := &Checker{
		Root:         f.root,
		Accounts:     []cfg_acc.AccountConfig{{Name: "work", Type: "gmail"}},
		OwnAddresses: map[string]bool{me: true},
		Reporter:     f.reporter,
		ClientFor: func(cfg_acc.AccountConfig) (CheckClient, error) {
			return wrapper, nil
		},
	}

	surfaced, err := checker.Due(context.Background(), f.sent.Due)
	if err != nil {
		t.Fatalf("Due err = %v", err)
	}
	if !wrapper.fired {
		t.Fatal("test setup: the re-record during the check never happened")
	}
	if len(surfaced) != 0 {
		t.Errorf("Due surfaced %+v; the reminder on record is due a week later, so this poll must not surface it", surfaced)
	}
	got := loadEntries(t, f.root)
	if len(got) != 1 || !got[0].Due.Equal(later.Due) || got[0].Surfaced {
		t.Errorf("record = %+v; want the re-recorded entry kept, unflagged, due %v", got, later.Due)
	}
	if view, err := virtual.Load(f.account, AwaitingView); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("awaiting view = %+v, %v; want none for a reminder that is not due", view, err)
	}
}
