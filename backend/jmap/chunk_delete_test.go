package jmap

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// A 501-message delete is sent as two Email/set destroy chunks. When the
// second chunk is refused wholesale -- either as a method-level serverFail
// naming no ID, or as a transport failure -- the backend must report a
// PartialMoveError naming exactly the messages from the failed chunk on, so
// the checking decorator purges what the server already destroyed from
// every folder index instead of treating the batch as having done nothing.
func TestChunkDeleteRefusedWholesale(t *testing.T) {
	t.Run("method error purges the confirmed chunk", func(t *testing.T) {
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
				Destroy []string `json:"destroy"`
			}
			_ = json.Unmarshal(in.MethodCalls[0][1], &args)
			d, _ := json.Marshal(args.Destroy)
			return fakeReply(req, http.StatusOK, fmt.Sprintf(`{"sessionState":"s","methodResponses":[["Email/set",{"accountId":"acc-1","destroyed":%s},"0"]]}`, d))
		})

		c := chunkBatchClient(acct, transport)

		ids := make([]mailemail.ID, 501)
		for i := range ids {
			ids[i] = mailemail.ID(fmt.Sprintf("m%03d", i))
		}
		for _, folder := range []string{"Inbox", "Archive"} {
			if err := folderindex.ReplaceAll(acct, folder, ids); err != nil {
				t.Fatal(err)
			}
		}

		checking := mailclient.NewCheckingMailClient(c, "test", nil)
		err := checking.DeleteMessages(ids, label.FromServer("Inbox"))
		if err == nil {
			t.Fatal("DeleteMessages of 501 messages with the second chunk refused wholesale returned nil")
		}
		var partial *mailclient.PartialMoveError
		if !errors.As(err, &partial) {
			t.Fatalf("error is %T (%v), want *mailclient.PartialMoveError naming the refused chunk", err, err)
		}
		if want := []mailemail.ID{ids[500]}; !slices.Equal(partial.Failed, want) {
			t.Errorf("PartialMoveError.Failed = %v, want %v (only the wholesale-refused chunk)", partial.Failed, want)
		}

		for _, folder := range []string{"Inbox", "Archive"} {
			got, idxErr := folderindex.IDs(acct, folder)
			if idxErr != nil {
				t.Fatal(idxErr)
			}
			if want := []mailemail.ID{ids[500]}; !slices.Equal(got, want) {
				t.Errorf("%s index after the delete = %v, want %v: destroyed messages must be purged from every index", folder, got, want)
			}
		}
	})

	t.Run("transport failure names only the failed chunk", func(t *testing.T) {
		ids := make([]mailemail.ID, 501)
		for i := range ids {
			ids[i] = mailemail.ID(fmt.Sprintf("id-%d", i))
		}

		accepted := ids[:500]
		reply, mErr := json.Marshal(accepted)
		if mErr != nil {
			t.Fatal(mErr)
		}
		transport := secondChunkFailsTransport(fmt.Sprintf(`{"sessionState":"s","methodResponses":[["Email/set",{"accountId":"acc-1","destroyed":%s},"0"]]}`, reply))

		c := chunkBatchClient(cachedir.At(t.TempDir()), transport)

		err := c.DeleteMessages(ids, label.FromServer("Inbox"))
		var partial *mailclient.PartialMoveError
		if !errors.As(err, &partial) {
			t.Fatalf("DeleteMessages error = %v, want a *mailclient.PartialMoveError naming the undestroyed chunk", err)
		}
		if !slices.Contains(partial.Failed, mailemail.ID("id-500")) {
			t.Errorf("PartialMoveError.Failed = %v, want id-500 (the failed chunk) named", partial.Failed)
		}
		if slices.Contains(partial.Failed, mailemail.ID("id-0")) {
			t.Errorf("PartialMoveError.Failed = %v, want id-0 (confirmed destroyed in chunk 1) not named", partial.Failed)
		}
	})
}
