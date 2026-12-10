package outlook

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/mailclient"
)

// TestMoveEmail404IsMessageGone: a 404 from Graph's move endpoint says the message
// no longer exists on the server. mailclient.ErrMessageGone exists for
// exactly that answer ("a caller that was only finishing a removal may
// take it as done" -- transfer's journal recovery checks it on the
// remover, which for a server account is a move to trash), and Gmail's
// single-message modify already maps its 404 to it. Outlook returns a
// bare graphStatusError, so errors.Is(err, ErrMessageGone) is false and
// recovery keeps retrying a message that is already gone.
func TestMoveEmail404IsMessageGone(t *testing.T) {
	ft := &backendtest.FaultTransport{}
	c, _ := faultClient(t, ft, 5*time.Second)
	ft.Next = mockTransport(func(req *http.Request) *http.Response {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/move") {
			return statusResponse(http.StatusNotFound, "", `{"error":{"code":"ErrorItemNotFound","message":"gone"}}`)
		}
		return fakeGraph(req)
	})
	err := c.MoveEmail(m1, inbox, archive)
	if err == nil {
		t.Fatal("MoveEmail returned nil after Graph answered 404")
	}
	if !errors.Is(err, mailclient.ErrMessageGone) {
		t.Errorf("MoveEmail error = %v; want it to wrap mailclient.ErrMessageGone for a 404 (message gone)", err)
	}
}
