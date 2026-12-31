package gmail

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

// fakeLabelIDs resolves the labels an account has, as the API would.
func fakeLabelIDs(known map[string]string) func(string) (string, error) {
	return func(name string) (string, error) {
		if id, ok := known[name]; ok {
			return id, nil
		}
		return "", fmt.Errorf("label %q: %w", name, errLabelNotFound)
	}
}

// A missing "Archive" label is no label on either side of a move: archiving
// removes the source label alone, and moving the message back -- what undo
// does -- adds the destination label alone. It used to be special only as a
// destination, so the move back failed to resolve its source.
func TestMoveLabelChange(t *testing.T) {
	withArchive := map[string]string{"INBOX": "INBOX", "Archive": "Label_9", "TRASH": "TRASH", "SENT": "SENT", "DRAFT": "DRAFT"}
	noArchive := map[string]string{"INBOX": "INBOX", "TRASH": "TRASH"}
	tests := []struct {
		name               string
		known              map[string]string
		source, dest       string
		wantAdd, wantRemov []string
		wantErr            bool
	}{
		{name: "archive without the label", known: noArchive, source: "INBOX", dest: "Archive", wantRemov: []string{"INBOX"}},
		{name: "back from archive without the label", known: noArchive, source: "Archive", dest: "INBOX", wantAdd: []string{"INBOX"}},
		{name: "archive with the label", known: withArchive, source: "INBOX", dest: "Archive", wantAdd: []string{"Label_9"}, wantRemov: []string{"INBOX"}},
		{name: "back from archive with the label", known: withArchive, source: "Archive", dest: "INBOX", wantAdd: []string{"INBOX"}, wantRemov: []string{"Label_9"}},
		{name: "out of trash", known: noArchive, source: "TRASH", dest: "INBOX", wantAdd: []string{"INBOX"}, wantRemov: []string{"TRASH"}},
		{name: "never out of sent", known: withArchive, source: "SENT", dest: "Archive", wantAdd: []string{"Label_9"}},
		{name: "sent to trash", known: withArchive, source: "SENT", dest: "TRASH", wantAdd: []string{"TRASH"}},
		{name: "sent back from trash", known: withArchive, source: "TRASH", dest: "SENT", wantRemov: []string{"TRASH"}},
		{name: "draft to trash", known: withArchive, source: "DRAFT", dest: "TRASH", wantAdd: []string{"TRASH"}},
		{name: "draft back from trash", known: withArchive, source: "TRASH", dest: "DRAFT", wantRemov: []string{"TRASH"}},
		{name: "a draft cannot be archived", known: withArchive, source: "DRAFT", dest: "Archive", wantErr: true},
		{name: "unknown source", known: noArchive, source: "Nowhere", dest: "INBOX", wantErr: true},
		{name: "unknown destination", known: noArchive, source: "INBOX", dest: "Nowhere", wantErr: true},
	}
	for _, tt := range tests {
		add, remove, err := moveLabelChange(fakeLabelIDs(tt.known), tt.source, tt.dest)
		if (err != nil) != tt.wantErr {
			t.Fatalf("%s: err = %v, want error %v", tt.name, err, tt.wantErr)
		}
		if !slices.Equal(add, tt.wantAdd) || !slices.Equal(remove, tt.wantRemov) {
			t.Errorf("%s: add %v remove %v, want add %v remove %v", tt.name, add, remove, tt.wantAdd, tt.wantRemov)
		}
	}
}

// Only a listing of Spam or Trash includes trashed mail: Gmail leaves a
// trashed message's other labels on, so any other folder would show it.
func TestFolderListingLeavesOutTrashedMail(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]string{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		asked[r.URL.Query().Get("labelIds")] = r.URL.Query().Get("includeSpamTrash")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
	}))
	defer ts.Close()
	srv := newGmailTestService(t, ts)
	for label, want := range map[string]string{
		"SENT": "false", "DRAFT": "false", "INBOX": "false", "Label_9": "false", "SPAM": "true", "TRASH": "true",
	} {
		if _, err := listFolderMessageIDs(context.Background(), srv, label, label, 10); err != nil {
			t.Fatal(err)
		}
		if asked[label] != want {
			t.Errorf("listing %s: includeSpamTrash = %q, want %q", label, asked[label], want)
		}
		if _, err := fetchFolderQueryIDs(context.Background(), srv, label, label, 10, "is:unread"); err != nil {
			t.Fatal(err)
		}
		if asked[label] != want {
			t.Errorf("unread lane of %s: includeSpamTrash = %q, want %q", label, asked[label], want)
		}
	}
}
