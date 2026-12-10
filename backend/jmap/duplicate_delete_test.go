package jmap

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	mailemail "github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// DeleteMessages is handed the same message ID twice in one call, the
// second occurrence falling in the second 500-message chunk. The server
// (a faithful sequential destroy: the first destroys the ID, the second
// answers notFound for the now-gone message) destroyed every distinct
// message it was asked for, so the delete must report success and purge
// every one of those IDs from every folder index. Reporting the repeated
// ID as "failed" makes the decorator keep it listed in every index,
// although the server no longer holds it anywhere.
func TestDeleteMessages_DuplicateID(t *testing.T) {
	acct := cachedir.At(t.TempDir())

	destroyed := map[string]bool{}
	transport := mockTransport(func(req *http.Request) *http.Response {
		body, _ := io.ReadAll(req.Body)
		_ = req.Body.Close()
		var in struct {
			MethodCalls [][3]json.RawMessage `json:"methodCalls"`
		}
		_ = json.Unmarshal(body, &in)
		var args struct {
			Destroy []string `json:"destroy"`
		}
		_ = json.Unmarshal(in.MethodCalls[0][1], &args)
		var gone []string
		notGone := map[string]any{}
		for _, id := range args.Destroy {
			if destroyed[id] {
				notGone[id] = map[string]any{"type": "notFound", "description": "already destroyed"}
				continue
			}
			destroyed[id] = true
			gone = append(gone, id)
		}
		g, _ := json.Marshal(gone)
		n, _ := json.Marshal(notGone)
		return fakeReply(req, http.StatusOK, fmt.Sprintf(`{"sessionState":"s","methodResponses":[["Email/set",{"accountId":"acc-1","destroyed":%s,"notDestroyed":%s},"0"]]}`, g, n))
	})

	c := chunkBatchClient(acct, transport)

	unique := make([]mailemail.ID, 0, 500)
	unique = append(unique, "m-target")
	for i := 0; i < 499; i++ {
		unique = append(unique, mailemail.ID(fmt.Sprintf("f%03d", i)))
	}
	ids := append(append([]mailemail.ID{}, unique...), "m-target")
	for _, folder := range []string{"Inbox", "Archive"} {
		if err := folderindex.ReplaceAll(acct, folder, unique); err != nil {
			t.Fatal(err)
		}
	}

	checking := mailclient.NewCheckingMailClient(c, "test", nil)
	if err := checking.DeleteMessages(ids, label.FromServer("Inbox")); err != nil {
		t.Errorf("DeleteMessages with a repeated ID destroyed every distinct message, yet returned %v", err)
	}
	for _, folder := range []string{"Inbox", "Archive"} {
		got, idxErr := folderindex.IDs(acct, folder)
		if idxErr != nil {
			t.Fatal(idxErr)
		}
		if len(got) != 0 {
			t.Errorf("%s index after the delete = %v, want empty: every destroyed ID, the repeated one included, must be purged", folder, got)
		}
	}
}
