package gmail

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	gmailapi "google.golang.org/api/gmail/v1"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// TestLaterBatchFailureNamesWhatWasNotChanged: a change of more messages than
// one request takes goes out in batches. When the second fails the first has
// happened, so the error must say which messages did not change; a bare error
// left the cache and undo believing that nothing did.
func TestLaterBatchFailureNamesWhatWasNotChanged(t *testing.T) {
	ids := make([]string, gmailBatchLimit+2)
	for i := range ids {
		ids[i] = fmt.Sprintf("m%d", i)
	}
	ops := map[string]func(*gmailapi.Service) error{
		"modify": func(srv *gmailapi.Service) error { return modifyMessages(srv, ids, []string{"TRASH"}, nil) },
		"delete": func(srv *gmailapi.Service) error { return batchDeleteChunked(srv, ids) },
	}
	for name, run := range ops {
		for failing, want := range map[int][]string{1: nil, 2: ids[:gmailBatchLimit]} {
			t.Run(fmt.Sprintf("%s, batch %d fails", name, failing), func(t *testing.T) {
				sent := 0
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					sent++
					if sent == failing {
						w.WriteHeader(http.StatusForbidden)
						return
					}
					w.WriteHeader(http.StatusNoContent)
				}))
				defer ts.Close()

				err := run(newGmailTestService(t, ts))
				if err == nil {
					t.Fatal("a failed batch was reported as success")
				}
				got := email.IDStrings(mailclient.AcceptedIDs(email.IDs(ids), err))
				if !slices.Equal(got, want) {
					t.Errorf("reported %d messages changed, want %d", len(got), len(want))
				}
			})
		}
	}
}
