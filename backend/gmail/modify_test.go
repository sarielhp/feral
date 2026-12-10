package gmail

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// TestSetFlaggedGmail_AddsAndRemovesStarred: flagging is the STARRED
// label added through batchModify, unflagging it removed, and no other
// label rides along either way.
func TestSetFlaggedGmail_AddsAndRemovesStarred(t *testing.T) {
	cases := []struct {
		name    string
		flagged bool
		add     []string
		remove  []string
	}{
		{"flag", true, []string{"STARRED"}, nil},
		{"unflag", false, nil, []string{"STARRED"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var body []byte
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ = io.ReadAll(r.Body)
				if !strings.HasSuffix(r.URL.Path, "/batchModify") {
					t.Errorf("request went to %q, want batchModify", r.URL.Path)
				}
				w.WriteHeader(http.StatusNoContent)
			}))
			defer ts.Close()

			if err := setFlaggedGmail(newGmailTestService(t, ts), []email.ID{"m1", "m2"}, tc.flagged); err != nil {
				t.Fatalf("setFlaggedGmail: %v", err)
			}
			var req struct {
				IDs            []string `json:"ids"`
				AddLabelIDs    []string `json:"addLabelIds"`
				RemoveLabelIDs []string `json:"removeLabelIds"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				t.Fatalf("request body %s: %v", body, err)
			}
			if len(req.IDs) != 2 {
				t.Errorf("ids = %v, want both messages", req.IDs)
			}
			if strings.Join(req.AddLabelIDs, ",") != strings.Join(tc.add, ",") {
				t.Errorf("addLabelIds = %v, want %v", req.AddLabelIDs, tc.add)
			}
			if strings.Join(req.RemoveLabelIDs, ",") != strings.Join(tc.remove, ",") {
				t.Errorf("removeLabelIds = %v, want %v", req.RemoveLabelIDs, tc.remove)
			}
		})
	}
}

// TestModifyMessages_OneMessageReportsGone: one message is changed through
// messages.modify, whose 404 for a deleted message becomes ErrMessageGone;
// batchModify would have answered success. Several still go as one batch.
func TestModifyMessages_OneMessageReportsGone(t *testing.T) {
	cases := []struct {
		name     string
		ids      []string
		status   int
		wantPath string
		wantGone bool
	}{
		{"one, present", []string{"m1"}, http.StatusOK, "/messages/m1/modify", false},
		{"one, deleted", []string{"m1"}, http.StatusNotFound, "/messages/m1/modify", true},
		{"several", []string{"m1", "m2"}, http.StatusNoContent, "/messages/batchModify", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var path string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.Path
				if tc.status == http.StatusNotFound {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"error":{"code":404,"message":"Requested entity was not found."}}`))
					return
				}
				if tc.status == http.StatusOK {
					_, _ = w.Write([]byte(`{"id":"m1"}`))
					return
				}
				w.WriteHeader(tc.status)
			}))
			defer ts.Close()

			err := modifyMessages(newGmailTestService(t, ts), tc.ids, []string{"INBOX"}, []string{"Label_1"})
			if !strings.HasSuffix(path, tc.wantPath) {
				t.Errorf("request went to %q, want ...%s", path, tc.wantPath)
			}
			if got := errors.Is(err, mailclient.ErrMessageGone); got != tc.wantGone {
				t.Errorf("err = %v; ErrMessageGone = %v, want %v", err, got, tc.wantGone)
			}
			if !tc.wantGone && err != nil {
				t.Errorf("err = %v, want nil", err)
			}
		})
	}
}
