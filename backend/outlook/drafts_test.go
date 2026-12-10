package outlook

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/label"
)

// TestFailedUpload_RemovesItsDraftOnlyWhenRefused: an upload creates a
// draft first, and every failure after that left it in Drafts -- a retry
// added another. A draft Graph refused to file is deleted; one whose move
// may have happened is kept, because under immutable IDs it is the moved
// message. A send creates no draft any more (/me/sendMail carries the
// MIME direct), so a refused or failed send discards nothing.
func TestFailedUpload_RemovesItsDraftOnlyWhenRefused_SendCreatesNone(t *testing.T) {
	upload := func(c *client) error {
		_, err := c.UploadRawEmail([]byte(fakeMIME), label.FromServer("Archive"))
		return err
	}
	send := func(c *client) error { return c.SendEmail([]byte(fakeMIME)) }
	cases := []struct {
		name      string
		route     string
		status    int
		run       func(*client) error
		discarded bool
	}{
		{"upload refused 403", "/draft-1/move", http.StatusForbidden, upload, true},
		{"upload throttled out", "/draft-1/move", http.StatusServiceUnavailable, upload, true},
		{"upload failed 500", "/draft-1/move", http.StatusInternalServerError, upload, false},
		{"send refused 403", "/me/sendMail", http.StatusForbidden, send, false},
		{"send throttled 503", "/me/sendMail", http.StatusServiceUnavailable, send, false},
		{"send failed 500", "/me/sendMail", http.StatusInternalServerError, send, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ft := &backendtest.FaultTransport{}
			c, wire := faultClient(t, ft, 5*time.Second)
			ft.Next = mockTransport(func(req *http.Request) *http.Response {
				if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, tc.route) {
					return statusResponse(tc.status, "0", `{"error":{"code":"Refused"}}`)
				}
				return fakeGraph(req)
			})
			if err := tc.run(c); err == nil {
				t.Fatal("the attempt returned nil")
			}
			deleted := wire.sent["POST /v1.0/me/messages/draft-1/permanentDelete"] > 0
			if deleted != tc.discarded {
				t.Errorf("draft deleted = %v, want %v", deleted, tc.discarded)
			}
		})
	}
}
