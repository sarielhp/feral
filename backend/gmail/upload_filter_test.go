package gmail

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	gmailapi "google.golang.org/api/gmail/v1"
)

func TestFilterCorrection(t *testing.T) {
	tests := []struct {
		name               string
		have               []string
		dest               string
		wantAdd, wantRemov []string
	}{
		{"untouched inbox", []string{"INBOX", "UNREAD"}, "INBOX", nil, nil},
		{"filter archived and labeled", []string{"Label_7", "UNREAD"}, "INBOX", []string{"INBOX"}, []string{"Label_7"}},
		{"filter labeled but kept in inbox", []string{"INBOX", "Label_7", "STARRED"}, "INBOX", nil, []string{"Label_7"}},
		{"filter deleted it", []string{"TRASH"}, "INBOX", []string{"INBOX"}, []string{"TRASH"}},
		{"filter sent it to spam", []string{"SPAM", "Label_2"}, "INBOX", []string{"INBOX"}, []string{"SPAM", "Label_2"}},
		{"upload to a user label keeps it", []string{"Label_3", "Label_9"}, "Label_3", nil, []string{"Label_9"}},
		{"category and importance stay", []string{"INBOX", "IMPORTANT", "CATEGORY_UPDATES"}, "INBOX", nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			add, remove := filterCorrection(tc.have, tc.dest)
			if !slices.Equal(add, tc.wantAdd) || !slices.Equal(remove, tc.wantRemov) {
				t.Errorf("filterCorrection(%v, %s) = add %v remove %v; want add %v remove %v",
					tc.have, tc.dest, add, remove, tc.wantAdd, tc.wantRemov)
			}
		})
	}
}

// A filter that archived and labeled an inserted message is undone with one
// modify request; a message no filter touched gets no request at all. The
// labels come from the insert response (inserted); only a response without
// them sends a read-back, which answers stored.
func TestUndoFilterSorting(t *testing.T) {
	for _, tc := range []struct {
		inserted, stored []string
		wantModify       bool
	}{
		{[]string{"Label_7"}, nil, true},
		{[]string{"INBOX"}, nil, false},
		{nil, []string{"Label_7"}, true},
		{nil, []string{"INBOX"}, false},
	} {
		var modify *gmailapi.ModifyMessageRequest
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages/m1"):
				if tc.inserted != nil {
					http.Error(w, "read back although insert reported the labels", http.StatusTeapot)
					return
				}
				_ = json.NewEncoder(w).Encode(gmailapi.Message{Id: "m1", LabelIds: tc.stored})
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/messages/m1/modify"):
				body, _ := io.ReadAll(r.Body)
				modify = &gmailapi.ModifyMessageRequest{}
				_ = json.Unmarshal(body, modify)
				_ = json.NewEncoder(w).Encode(gmailapi.Message{Id: "m1", LabelIds: []string{"INBOX"}})
			default:
				http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
			}
		}))
		err := undoFilterSorting(newGmailTestService(t, ts), "m1", tc.inserted, "INBOX")
		ts.Close()
		if err != nil {
			t.Fatalf("case %+v: %v", tc, err)
		}
		if !tc.wantModify {
			if modify != nil {
				t.Errorf("case %+v: modify sent %+v; want none", tc, modify)
			}
			continue
		}
		if modify == nil || !slices.Equal(modify.AddLabelIds, []string{"INBOX"}) || !slices.Equal(modify.RemoveLabelIds, []string{"Label_7"}) {
			t.Errorf("case %+v: modify = %+v; want add INBOX remove Label_7", tc, modify)
		}
	}
}
