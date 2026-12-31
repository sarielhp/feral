package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/snooze"
	"github.com/sarielhp/feral/watcher"
)

// movedIDs is the set of message IDs the mock says it actually moved.
func movedIDs(client *mailclient.MockMailClient) map[email.ID]bool {
	moved := map[email.ID]bool{}
	for _, record := range client.MovedEmails {
		for _, id := range record.MessageIDs {
			moved[id] = true
		}
	}
	return moved
}

// cancelOnWarningReporter records report lines and cancels the watch on its
// first warning, so one poll cycle with a failed flush is the whole test.
type cancelOnWarningReporter struct {
	*notifyRecordingReporter
	stop context.CancelFunc
}

func (r cancelOnWarningReporter) Warnf(f string, a ...any) {
	r.notifyRecordingReporter.Warnf(f, a...)
	if r.stop != nil {
		r.stop()
	}
}

// An organize batch that the server partly refuses must name the refusal as a
// PartialMoveError while still counting only the messages it accepted.
func TestRunnerFaults_OrganizePartialRefusal(t *testing.T) {
	refused := errors.New("refused")
	cases := []struct {
		name    string
		resolve func(OrganizeService, mailclient.MailClient) (label.Folder, error)
	}{
		{"archive", OrganizeService.ResolveArchiveTarget},
		{"trash", OrganizeService.ResolveTrashTarget},
		{"spam", OrganizeService.ResolveSpamTarget},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &mailclient.MockMailClient{
				Labels: []string{"INBOX", "Archive", "Trash", "Spam"},
				SystemFolderVals: map[label.Role]string{
					label.RoleArchive: "Archive",
					label.RoleTrash:   "Trash",
					label.RoleSpam:    "Spam",
				},
				DownloadedIDs: map[string][]email.ID{"INBOX": {"m1", "m2"}},
				FailOnMessage: map[email.ID]error{"m2": refused},
			}
			svc := OrganizeService{Rep: report.Discard()}
			target, err := tc.resolve(svc, client)
			if err != nil {
				t.Fatalf("resolve %s target: %v", tc.name, err)
			}
			err = svc.All(&cfg_g.Config{}, client, "INBOX", target)
			if err == nil {
				t.Fatal("All succeeded despite m2 being refused")
			}
			var partial *mailclient.PartialMoveError
			if !errors.As(err, &partial) {
				t.Fatalf("All err = %v, want a *PartialMoveError", err)
			}
			moved := movedIDs(client)
			if !moved["m1"] {
				t.Errorf("m1 was accepted by the server but not recorded as moved; moved = %v", moved)
			}
			if moved["m2"] {
				t.Errorf("refused m2 was recorded as moved; moved = %v", moved)
			}
		})
	}
}

// A due snooze whose wake fails must report the failure and keep its record,
// because the record is the only thing that can bring the message back.
func TestRunnerFaults_SnoozeWakeFailureKeepsRecord(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	entry := snooze.Entry{
		Account:    "work",
		ID:         "m1",
		Until:      now.Add(-time.Minute),
		FromFolder: "INBOX",
		Folder:     "Snoozed",
		Subject:    "Lunch",
		SnoozedAt:  now.Add(-time.Hour),
	}
	if _, err := snooze.Put(root, entry, false); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{
		Paths:           cfg_g.Paths{CacheRoot: root},
		SelectedAccount: "work",
		Accounts:        []cfg_acc.AccountConfig{{Name: "work", Type: "jmap"}},
	}
	moveErr := errors.New("503 service unavailable")
	client := &mailclient.MockMailClient{
		Cfg:    cfg,
		FailOn: map[string]error{"MoveEmail": moveErr},
	}
	svc := SnoozeService{
		Rep: report.Discard(),
		Now: func() time.Time { return now },
		ClientFor: func(cfg_acc.AccountConfig, *cfg_g.Config) (snooze.WakeClient, error) {
			return client, nil
		},
	}
	woken, err := svc.Wake(cfg, nil)
	if err == nil {
		t.Fatal("Wake reported success despite MoveEmail failing")
	}
	if !errors.Is(err, moveErr) {
		t.Errorf("Wake err = %v, want it to wrap %v", err, moveErr)
	}
	if len(woken) != 0 {
		t.Errorf("Wake returned %d woken entries, want 0", len(woken))
	}
	record, loadErr := snooze.Load(root)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if len(record.Entries) != 1 || record.Entries[0].ID != "m1" {
		t.Errorf("snooze record after failed wake = %+v, want the m1 entry kept", record.Entries)
	}
}

// Snoozing a batch with one refused message must return an error and keep
// exactly the records whose moves succeeded.
func TestRunnerFaults_SnoozePartialRefusal(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	until := now.Add(time.Hour)
	cfg := &cfg_g.Config{
		Paths:           cfg_g.Paths{CacheRoot: root},
		SelectedAccount: "work",
		Accounts:        []cfg_acc.AccountConfig{{Name: "work", Type: "jmap"}},
	}
	refuseErr := errors.New("refused")
	client := &mailclient.MockMailClient{
		Cfg:           cfg,
		Labels:        []string{"INBOX", "Snoozed"},
		FailOnMessage: map[email.ID]error{"m2": refuseErr},
	}
	svc := SnoozeService{Rep: report.Discard(), Now: func() time.Time { return now }}
	items := []snooze.Item{{ID: "m1", Folder: "INBOX"}, {ID: "m2", Folder: "INBOX"}}
	done, err := svc.Snooze(cfg, client, items, until)
	if err == nil {
		t.Fatal("Snooze reported success despite m2 being refused")
	}
	if !errors.Is(err, refuseErr) {
		t.Errorf("Snooze err = %v, want it to wrap %v", err, refuseErr)
	}
	if len(done) != 1 || done[0].ID != "m1" {
		t.Errorf("Snooze done = %+v, want only m1", done)
	}
	record, loadErr := snooze.Load(root)
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if len(record.Entries) != 1 || record.Entries[0].ID != "m1" {
		t.Errorf("snooze record = %+v, want only the moved m1", record.Entries)
	}
	moved := movedIDs(client)
	if !moved["m1"] {
		t.Errorf("m1 was snoozed but not recorded as moved; moved = %v", moved)
	}
	if moved["m2"] {
		t.Errorf("refused m2 was recorded as moved; moved = %v", moved)
	}
}

// A failed unsubscribe mailto must be reported and must never be spooled to
// the outbox for a later run.
func TestRunnerFaults_UnsubscribeMailtoFailureDoesNotSpool(t *testing.T) {
	dir := t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: dir, CacheRoot: dir}}
	raw := []byte("From: News <news@list.example>\r\n" +
		"To: Me <me@work.example>\r\n" +
		"Subject: Weekly\r\n" +
		"Message-ID: <w1@list.example>\r\n" +
		"Date: Sun, 20 Sep 2026 10:00:00 +0000\r\n" +
		"List-Unsubscribe: <mailto:leave@list.example?subject=remove>\r\n" +
		"Content-Type: text/plain\r\n\r\nNews.\r\n")
	unsub, err := email.PrepareUnsubscribe(raw)
	if err != nil {
		t.Fatal(err)
	}
	unsub.From = "Me <me@work.example>"
	sendErr := errors.New("503 send failed")
	mock := &mailclient.MockMailClient{FailOn: map[string]error{"SendEmail": sendErr}}
	svc := UnsubscribeService{Rep: report.Discard()}
	err = unsub.CarryOut(svc.effects(cfg, mock), cfg.ConfigDir)
	if !errors.Is(err, sendErr) {
		t.Fatalf("unsubscribe err = %v, want it to be %v", err, sendErr)
	}
	entries, listErr := outbox.List(outbox.Dir(cfg.CacheRoot))
	if listErr != nil {
		t.Fatal(listErr)
	}
	if len(entries) != 0 {
		t.Errorf("failed mailto spooled %d outbox entr(ies)", len(entries))
	}
}

// An mbox save whose folder download fails must return the failure and create
// no output file.
func TestRunnerFaults_MboxSaveDownloadFailureLeavesFileUntouched(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "out.mbox")
	downloadErr := errors.New("503 download failed")
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir, ConfigDir: dir}}
	client := &mailclient.MockMailClient{
		Cfg:    cfg,
		Labels: []string{"INBOX"},
		FailOn: map[string]error{"FetchAndDownloadEmails": downloadErr},
	}
	n, err := appendClientFolderToMbox(cfg, client, "INBOX", path, report.Discard())
	if err == nil {
		t.Fatal("appendClientFolderToMbox reported success despite download failing")
	}
	if !errors.Is(err, downloadErr) {
		t.Errorf("appendClientFolderToMbox err = %v, want it to wrap %v", err, downloadErr)
	}
	if n != 0 {
		t.Errorf("appendClientFolderToMbox wrote %d messages, want 0", n)
	}
	if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("output mbox %s exists after a failed download (stat err = %v)", path, statErr)
	}
}

// A watch flush failure must reach the reporter without panicking and leave
// the queued message in the outbox.
func TestRunnerFaults_WatchSurfacesFlushFailure(t *testing.T) {
	dir := t.TempDir()
	mbox := filepath.Join(dir, "inbox.mbox")
	if err := os.WriteFile(mbox, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &cfg_g.Config{
		Paths:           cfg_g.Paths{CacheRoot: dir, ConfigDir: dir},
		SelectedAccount: "acct",
		Accounts:        []cfg_acc.AccountConfig{{Name: "acct", Type: "mbox", Path: mbox}},
	}
	queueFlushFixture(t, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	recorder := &notifyRecordingReporter{}
	rep := cancelOnWarningReporter{notifyRecordingReporter: recorder, stop: cancel}
	svc := WatchService{Rep: rep}
	if err := svc.Watch(ctx, cfg, watcher.Options{Interval: time.Hour, NoNotify: true}); err != nil {
		t.Fatalf("Watch err = %v; lines = %v", err, recorder.lines)
	}
	surfaced := false
	for _, line := range recorder.lines {
		if strings.Contains(line, "queued message not sent") {
			surfaced = true
			break
		}
	}
	if !surfaced {
		t.Errorf("flush failure not surfaced through the reporter; lines = %v", recorder.lines)
	}
	entries, err := outbox.List(outbox.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("outbox entries = %d, want the queued entry kept", len(entries))
	}
}
