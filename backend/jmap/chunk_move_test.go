package jmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"

	"git.sr.ht/~rockorager/go-jmap"
)

// chunkBatchClient builds a client whose mailboxes are already known, for the
// 501-message chunk tests below and in chunk_delete_test.go.
func chunkBatchClient(acct cachedir.Account, transport http.RoundTripper) *client {
	cfg := &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{Limit: 10}}
	return &client{
		config:  cfg,
		account: cfg_acc.AccountConfig{Name: "test"},
		accID:   "acc-1",
		mailboxID: map[string]jmap.ID{
			"Inbox": "mb-inbox", "Archive": "mb-archive", "Spam": "mb-spam",
		},
		client: &jmap.Client{
			SessionEndpoint: "https://test.local/session",
			Session:         newTestMailSession("https://test.local/api"),
			HttpClient:      &http.Client{Transport: problemTransport{next: transport}},
		},
		rep: report.Or(nil),
	}
}

// secondChunkFailsTransport answers the first request with firstBody -- a
// confirmed first Email/set chunk -- and every later request with a 500.
func secondChunkFailsTransport(firstBody string) mockTransport {
	calls := 0
	return func(req *http.Request) *http.Response {
		calls++
		if calls == 1 {
			return &http.Response{
				StatusCode: 200,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(firstBody)),
				Request:    req,
			}
		}
		return &http.Response{
			StatusCode: 500,
			Status:     "500 Internal Server Error",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("boom")),
			Request:    req,
		}
	}
}

// A 501-message move is sent as two Email/set chunks. When the second chunk
// is refused wholesale -- either as a method-level serverFail naming no ID,
// or as a transport failure -- the chunks the server already confirmed must
// still be reconcilable: the backend must report a PartialMoveError naming
// exactly the messages from the failed chunk on, so the checking decorator
// reindexes what did move instead of treating the batch as having done
// nothing.
func TestChunkMoveRefusedWholesale(t *testing.T) {
	t.Run("method error reindexes the confirmed chunk", func(t *testing.T) {
		acct := cachedir.At(t.TempDir())

		setCalls := 0
		transport := mockTransport(func(req *http.Request) *http.Response {
			body, _ := io.ReadAll(req.Body)
			_ = req.Body.Close()
			var in struct {
				MethodCalls [][3]json.RawMessage `json:"methodCalls"`
			}
			_ = json.Unmarshal(body, &in)
			setCalls++
			if setCalls >= 2 {
				return fakeReply(req, http.StatusOK, `{"sessionState":"s","methodResponses":[["error",{"type":"serverFail","description":"boom"},"0"]]}`)
			}
			var args struct {
				Update map[string]json.RawMessage `json:"update"`
			}
			_ = json.Unmarshal(in.MethodCalls[0][1], &args)
			updated := make(map[string]any, len(args.Update))
			for id := range args.Update {
				updated[id] = nil
			}
			u, _ := json.Marshal(updated)
			return fakeReply(req, http.StatusOK, fmt.Sprintf(`{"sessionState":"s","methodResponses":[["Email/set",{"accountId":"acc-1","updated":%s},"0"]]}`, u))
		})

		c := chunkBatchClient(acct, transport)

		ids := make([]mailemail.ID, 501)
		for i := range ids {
			ids[i] = mailemail.ID(fmt.Sprintf("m%03d", i))
		}
		if err := folderindex.ReplaceAll(acct, "Inbox", ids); err != nil {
			t.Fatal(err)
		}

		checking := mailclient.NewCheckingMailClient(c, "test", nil)
		err := checking.MoveEmail(ids, label.FromServer("Inbox"), label.FromServer("Archive"))
		if err == nil {
			t.Fatal("MoveEmail of 501 messages with the second chunk refused wholesale returned nil")
		}
		var partial *mailclient.PartialMoveError
		if !errors.As(err, &partial) {
			t.Fatalf("error is %T (%v), want *mailclient.PartialMoveError naming the refused chunk", err, err)
		}
		if want := []mailemail.ID{ids[500]}; !slices.Equal(partial.Failed, want) {
			t.Errorf("PartialMoveError.Failed = %v, want %v (only the wholesale-refused chunk)", partial.Failed, want)
		}

		inbox, idxErr := folderindex.IDs(acct, "Inbox")
		if idxErr != nil {
			t.Fatal(idxErr)
		}
		if want := []mailemail.ID{ids[500]}; !slices.Equal(inbox, want) {
			t.Errorf("Inbox index after the move = %v, want %v: the 500 confirmed moves must leave the source index", inbox, want)
		}
		archive, _ := folderindex.IDs(acct, "Archive")
		if !slices.Equal(archive, ids[:500]) {
			t.Errorf("Archive index after the move holds %d IDs, want the 500 confirmed moves", len(archive))
		}
	})

	t.Run("transport failure names only the failed chunk", func(t *testing.T) {
		ids := make([]mailemail.ID, 501)
		for i := range ids {
			ids[i] = mailemail.ID(fmt.Sprintf("id-%d", i))
		}

		accepted := make(map[mailemail.ID]any)
		for _, id := range ids[:500] {
			accepted[id] = nil
		}
		reply, mErr := json.Marshal(accepted)
		if mErr != nil {
			t.Fatal(mErr)
		}
		transport := secondChunkFailsTransport(fmt.Sprintf(`{"sessionState":"s","methodResponses":[["Email/set",{"accountId":"acc-1","updated":%s},"0"]]}`, reply))

		c := chunkBatchClient(cachedir.At(t.TempDir()), transport)

		err := c.MoveEmail(ids, label.FromServer("Inbox"), label.FromServer("Archive"))
		var partial *mailclient.PartialMoveError
		if !errors.As(err, &partial) {
			t.Fatalf("MoveEmail error = %v, want a *mailclient.PartialMoveError naming the unmoved chunk", err)
		}
		if !slices.Contains(partial.Failed, mailemail.ID("id-500")) {
			t.Errorf("PartialMoveError.Failed = %v, want id-500 (the failed chunk) named", partial.Failed)
		}
		if slices.Contains(partial.Failed, mailemail.ID("id-0")) {
			t.Errorf("PartialMoveError.Failed = %v, want id-0 (confirmed moved in chunk 1) not named", partial.Failed)
		}
	})
}
