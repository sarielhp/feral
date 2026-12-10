package outlook

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// SetFlagged PATCHes flag.flagStatus per message -- flagged or
// notFlagged -- and a message Graph refuses comes back named in a
// PartialMoveError while the rest are applied.
func TestOutlookSetFlagged_PatchesFlagStatus(t *testing.T) {
	bodies := map[string]string{}
	transport := mockTransport(func(req *http.Request) *http.Response {
		if req.Method != http.MethodPatch {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("not found")), Header: make(http.Header)}
		}
		body, _ := io.ReadAll(req.Body)
		id := req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]
		bodies[id] = string(body)
		if id == "m2" {
			return &http.Response{StatusCode: http.StatusBadRequest, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"bad"}}`)), Header: make(http.Header)}
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"id":"` + id + `"}`)), Header: make(http.Header)}
	})
	c := outlookTestClient(transport)

	err := c.SetFlagged([]email.ID{"m1", "m2", "m3"}, true)
	var partial *mailclient.PartialMoveError
	if !errors.As(err, &partial) {
		t.Fatalf("err = %v (%T), want a PartialMoveError", err, err)
	}
	if len(partial.Failed) != 1 || partial.Failed[0] != "m2" {
		t.Errorf("Failed = %v, want [m2]", partial.Failed)
	}
	for _, id := range []string{"m1", "m3"} {
		var patch struct {
			Flag struct {
				FlagStatus string `json:"flagStatus"`
			} `json:"flag"`
		}
		if err := json.Unmarshal([]byte(bodies[id]), &patch); err != nil {
			t.Fatalf("body for %s = %s: %v", id, bodies[id], err)
		}
		if patch.Flag.FlagStatus != "flagged" {
			t.Errorf("%s flagStatus = %q, want flagged (body %s)", id, patch.Flag.FlagStatus, bodies[id])
		}
	}

	bodies = map[string]string{}
	if err := c.SetFlagged([]email.ID{"m1"}, false); err != nil {
		t.Fatalf("unflagging: %v", err)
	}
	if !strings.Contains(bodies["m1"], `"notFlagged"`) {
		t.Errorf("unflag body = %s, want notFlagged", bodies["m1"])
	}
}
