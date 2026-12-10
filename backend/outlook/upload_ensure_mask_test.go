package outlook

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/label"
)

// TestUploadRawEmailReportsEnsureFailure: when the upload target folder is missing
// and Graph refuses to create it, UploadRawEmail must report that refusal
// -- as MoveEmail and CopyEmail do with their EnsureLabelExists error. It
// currently discards the EnsureLabelExists error (_ = ...) and returns the
// follow-up lookup's "folder not found", reporting a different failure
// from the one that happened and hiding the server's 500.
func TestUploadRawEmailReportsEnsureFailure(t *testing.T) {
	ft := &backendtest.FaultTransport{}
	c, _ := faultClient(t, ft, 5*time.Second)
	ft.Next = routeGraph(
		graphRoute{route: "GET /mailFolders", code: http.StatusOK, body: `{"value":[{"id":"f-inbox","displayName":"Inbox"}]}`},
		graphRoute{route: "POST /mailFolders", code: http.StatusInternalServerError, body: `{"error":{"code":"500","message":"create-boom"}}`},
	)
	_, err := c.UploadRawEmail([]byte(fakeMIME), label.FromServer("NewFolder"))
	if err == nil {
		t.Fatal("UploadRawEmail returned nil although Graph refused to create the target folder")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("UploadRawEmail error = %v; want the folder-creation refusal (status 500) reported, not a follow-up lookup failure", err)
	}
}
