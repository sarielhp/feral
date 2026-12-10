package jmap

import (
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// noQueryAnswerClient builds a client answered with no Email/query response
// at all, for the missing-answer tests below.
func noQueryAnswerClient(acct cachedir.Account, mailboxID map[string]jmap.ID) *client {
	return &client{
		config: &cfg_g.Config{
			AccountCache: acct,
			Policy:       cfg_g.Policy{Limit: 10},
		},
		account:   cfg_acc.AccountConfig{Name: "test"},
		accID:     "acc-1",
		mailboxID: mailboxID,
		rep:       report.Or(nil),
		client: &jmap.Client{
			Session:    newTestMailSession("https://test.local/api"),
			HttpClient: jsonTransportClient(`{"sessionState":"s","methodResponses":[]}`),
		},
	}
}

// An Email/query answer carrying no Email/query response at all is a failed
// listing, not an empty folder: the code that lists the latest inbox IDs
// says so outright ("No answer is not an empty inbox"). FetchAndDownloadEmails
// must therefore return an error and leave the folder's previous index in
// place, exactly as it does for a listing that fails any other way. Reading
// the missing answer as zero IDs clears the index although the server may
// still hold every message in the folder.
func TestFetchAndDownloadEmails_NoQueryResponseKeepsIndex(t *testing.T) {
	acct := cachedir.At(t.TempDir())
	seeded := []mailemail.ID{"old-1", "old-2"}
	if err := folderindex.ReplaceAll(acct, "Inbox", seeded); err != nil {
		t.Fatal(err)
	}

	c := noQueryAnswerClient(acct, map[string]jmap.ID{"Inbox": "mb-inbox"})

	_, err := c.FetchAndDownloadEmails(label.FromServer("Inbox"), "")
	if err == nil {
		t.Errorf("FetchAndDownloadEmails with no Email/query response returned nil, want an error")
	}
	got, idxErr := folderindex.IDs(acct, "Inbox")
	if idxErr != nil {
		t.Fatal(idxErr)
	}
	if !slices.Equal(got, seeded) {
		t.Errorf("folder index after the unanswered listing = %v, want %v untouched", got, seeded)
	}
}

// No Email/query answer at all is not an empty Spam folder: DeleteAllSpam
// must return an error instead of reporting the folder already empty.
func TestDeleteAllSpam_NoQueryResponse(t *testing.T) {
	c := noQueryAnswerClient(cachedir.At(t.TempDir()), map[string]jmap.ID{"Spam": "mb-spam"})

	if err := c.DeleteAllSpam(); err == nil {
		t.Fatal("DeleteAllSpam returned nil after the server sent no Email/query response")
	}
}

// No Email/query answer at all is not "no matches": SearchEmails must return
// an error instead of an empty result with a nil error.
func TestSearchEmails_NoQueryResponse(t *testing.T) {
	c := noQueryAnswerClient(cachedir.At(t.TempDir()), map[string]jmap.ID{"Inbox": "mb-inbox"})

	if _, err := c.SearchEmails("invoice", 10); err == nil {
		t.Fatal("SearchEmails returned nil ids and nil error after the server sent no Email/query response")
	}
}
