package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/watcher"
)

// notifyRecordingReporter records report lines and cancels the watch context
// on the first follow-up announcement, so one poll cycle is the test.
type notifyRecordingReporter struct {
	lines  []string
	cancel context.CancelFunc
}

func (r *notifyRecordingReporter) Infof(f string, a ...any) {
	line := fmt.Sprintf(f, a...)
	r.lines = append(r.lines, line)
	if strings.Contains(line, "No reply yet") && r.cancel != nil {
		r.cancel()
	}
}

func (r *notifyRecordingReporter) Successf(f string, a ...any) { r.Infof(f, a...) }
func (r *notifyRecordingReporter) Warnf(f string, a ...any)    { r.Infof(f, a...) }
func (r *notifyRecordingReporter) Errorf(f string, a ...any)   { r.Infof(f, a...) }
func (r *notifyRecordingReporter) Printf(f string, a ...any)   { r.Infof(f, a...) }
func (r *notifyRecordingReporter) Progress(int, int, string)   {}

// One account, however its name is spelled in the record, gets one
// "No reply yet" announcement per poll: the runner announces per account,
// and account identity is case-folded (the checker already groups the two
// spellings into one account and one awaiting view).
func TestWatchNotifiesOncePerAccountNameCase(t *testing.T) {
	root := t.TempDir()
	acctCache := cachedir.ForAccount(root, "work")
	cfg := &cfg_g.Config{
		Paths: cfg_g.Paths{CacheRoot: root},
		Accounts: []cfg_acc.AccountConfig{{
			Name: "work", Type: "mbox", Username: "me@example.com",
			Path: filepath.Join(root, "work.mbox"),
		}},
		SelectedAccount: "work",
	}
	if err := os.WriteFile(filepath.Join(root, "work.mbox"), []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	sent := time.Now().Add(-48 * time.Hour)
	due := time.Now().Add(-time.Hour)
	for i, id := range []string{"sent-1", "sent-2"} {
		raw := "Message-ID: <" + id + "@example.com>\r\nDate: " + sent.Format(time.RFC1123Z) +
			"\r\nFrom: Me <me@example.com>\r\nTo: other@example.com\r\nSubject: Q" +
			string(rune('1'+i)) + "\r\n\r\nbody\r\n"
		if err := msg.Store(acctCache, email.ID(id), []byte(raw), sent); err != nil {
			t.Fatal(err)
		}
		if err := folderindex.Add(acctCache, "Sent", email.ID(id)); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []followup.Entry{
		{Account: "work", ID: "sent-1", MessageID: "<sent-1@example.com>", Subject: "Q1", Sent: sent, Due: due, Created: sent},
		{Account: "WORK", ID: "sent-2", MessageID: "<sent-2@example.com>", Subject: "Q2", Sent: sent, Due: due, Created: sent},
	} {
		if err := followup.Put(root, e); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rep := &notifyRecordingReporter{cancel: cancel}
	svc := WatchService{Rep: rep}
	if err := svc.Watch(ctx, cfg, watcher.Options{Interval: time.Hour, NoNotify: true, NoFlush: true}); err != nil {
		t.Fatalf("Watch err = %v; lines = %v", err, rep.lines)
	}
	for _, e := range loadFollowups(t, root) {
		if !e.Surfaced {
			t.Fatalf("precondition: entry %+v was not surfaced", e)
		}
	}
	announced := 0
	for _, line := range rep.lines {
		if strings.Contains(line, "No reply yet") {
			announced++
		}
	}
	if announced != 1 {
		t.Errorf("No-reply announcements = %d, want 1 per account per poll; lines = %v", announced, rep.lines)
	}
}
