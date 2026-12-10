package organize_test

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/organize"
)

// A failed folder listing must surface as an error, not be swallowed into a
// guessed "Drafts" folder with a nil error: the guessed folder may hold
// nothing, so ListServerDrafts would report an empty folder as success
// although the server's real Drafts folder (here "Draft") was never listed.
// ResolveArchiveTarget and ResolveTrashTarget propagate this same listing
// error; ResolveDraftsTarget must too.
func TestResolveDraftsTargetReturnsListError(t *testing.T) {
	sentinel := errors.New("listing drafts folders failed")
	client := &mailclient.MockMailClient{
		Labels: []string{"INBOX", "Draft"},
		FailOn: map[string]error{"GetMatchingLabels": sentinel},
	}

	if _, err := organize.ResolveDraftsTarget(client); !errors.Is(err, sentinel) {
		t.Fatalf("ResolveDraftsTarget error = %v, want errors.Is(%v)", err, sentinel)
	}
	if _, drafts, err := organize.ListServerDrafts(client); !errors.Is(err, sentinel) {
		t.Fatalf("ListServerDrafts = drafts %v, err %v; want errors.Is(err, %v)", drafts, err, sentinel)
	}
}

// A failed folder listing must surface as an error, not be swallowed into a
// guessed "Sent" folder with a nil error: the guessed folder may hold
// nothing, so ListSentMessages (and a --sent prune consulting it) would
// report success against the wrong folder although the server's real Sent
// folder (here "Sent Items") was never listed. ResolveArchiveTarget and
// ResolveTrashTarget propagate this same listing error; ResolveSentTarget
// must too.
func TestResolveSentTargetReturnsListError(t *testing.T) {
	sentinel := errors.New("listing sent folders failed")
	client := &mailclient.MockMailClient{
		Labels: []string{"INBOX", "Sent Items"},
		FailOn: map[string]error{"GetMatchingLabels": sentinel},
	}

	if _, err := organize.ResolveSentTarget(client); !errors.Is(err, sentinel) {
		t.Fatalf("ResolveSentTarget error = %v, want errors.Is(%v)", err, sentinel)
	}
	if _, err := organize.ListSentMessages(client); !errors.Is(err, sentinel) {
		t.Fatalf("ListSentMessages error = %v, want errors.Is(%v)", err, sentinel)
	}
}
