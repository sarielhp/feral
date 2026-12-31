package organize_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/organize"
	"github.com/sarielhp/feral/report"
)

func TestResolveArchiveTarget(t *testing.T) {
	tests := []struct {
		name           string
		labels         []string
		receivedFolder string
		want           string
		wantErr        bool
	}{
		{
			name:    "Archive exact match",
			labels:  []string{"Inbox", "Archive", "Spam"},
			want:    "Archive",
			wantErr: false,
		},
		{
			name:    "Archive case-insensitive exact match",
			labels:  []string{"Inbox", "archive", "Spam"},
			want:    "archive",
			wantErr: false,
		},
		{
			name:    "Archive is not a nested namesake",
			labels:  []string{"Inbox", "[Gmail]/Archive", "Spam"},
			want:    "",
			wantErr: true,
		},
		{
			name:           "Configured receivedFolder exact match",
			labels:         []string{"Inbox", "custom-received", "Spam"},
			receivedFolder: "custom-received",
			want:           "custom-received",
			wantErr:        false,
		},
		{
			name:           "Configured receivedFolder is not a nested namesake",
			labels:         []string{"Inbox", "Personal/custom-received", "Spam"},
			receivedFolder: "custom-received",
			want:           "",
			wantErr:        true,
		},
		{
			name:    "Default received exact match",
			labels:  []string{"Inbox", "Received", "Spam"},
			want:    "Received",
			wantErr: false,
		},
		{
			name:    "Default received case-insensitive match",
			labels:  []string{"Inbox", "received", "Spam"},
			want:    "received",
			wantErr: false,
		},
		{
			name:    "Default received is not a nested namesake",
			labels:  []string{"Inbox", "Mail/received", "Spam"},
			want:    "",
			wantErr: true,
		},
		{
			name:    "Neither exists error",
			labels:  []string{"Inbox", "Spam", "Sent"},
			want:    "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &mailclient.MockMailClient{
				Labels: tt.labels,
				Cfg:    &cfg_g.Config{Policy: cfg_g.Policy{ReceivedFolder: tt.receivedFolder}},
			}
			got, err := organize.ResolveArchiveTarget(client)
			if (err != nil) != tt.wantErr {
				t.Fatalf("organize.ResolveArchiveTarget() error = %v, wantErr = %v", err, tt.wantErr)
			}
			if got.String() != tt.want {
				t.Errorf("organize.ResolveArchiveTarget() got = %v, want = %v", got, tt.want)
			}
		})
	}
}

func TestArchiveAll(t *testing.T) {
	tempDir := t.TempDir()

	config := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: tempDir}, AccountCache: cachedir.At(tempDir), Prefs: cfg_g.Prefs{Verbose: true}}

	client := &mailclient.MockMailClient{
		Labels: []string{"Inbox", "archive", "test/newsletter", "test/other", "spam"},
		Cfg:    config,
		DownloadedIDs: map[string][]email.ID{
			"Inbox":           {"msg1", "msg2"},
			"test/newsletter": {"msg3"},
			"test/other":      {"msg4", "msg5"},
		},
	}

	err := organize.All(report.Discard(), config, client, "inbox", label.FromServer("archive"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(client.MovedEmails) != 1 {
		t.Fatalf("expected 1 move operation, got %d", len(client.MovedEmails))
	}
	move := client.MovedEmails[0]
	if move.SourceLabel != "Inbox" || move.DestLabel != "archive" {
		t.Errorf("unexpected move source/dest: got %s -> %s, want Inbox -> archive", move.SourceLabel, move.DestLabel)
	}
	if len(move.MessageIDs) != 2 || move.MessageIDs[0] != "msg1" || move.MessageIDs[1] != "msg2" {
		t.Errorf("unexpected message IDs moved: %v", move.MessageIDs)
	}

	client.MovedEmails = nil

	err = organize.All(report.Discard(), config, client, "test", label.FromServer("archive"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(client.MovedEmails) != 2 {
		t.Fatalf("expected 2 move operations, got %d", len(client.MovedEmails))
	}

	var foundNewsletter, foundOther bool
	for _, m := range client.MovedEmails {
		switch {
		case m.SourceLabel == "test/newsletter":
			foundNewsletter = true
			if len(m.MessageIDs) != 1 || m.MessageIDs[0] != "msg3" {
				t.Errorf("unexpected newsletter IDs: %v", m.MessageIDs)
			}
		case m.SourceLabel == "test/other":
			foundOther = true
			if len(m.MessageIDs) != 2 || m.MessageIDs[0] != "msg4" || m.MessageIDs[1] != "msg5" {
				t.Errorf("unexpected other IDs: %v", m.MessageIDs)
			}
		default:
			t.Errorf("unexpected source label: %s", m.SourceLabel)
		}
		if m.DestLabel != "archive" {
			t.Errorf("unexpected dest label: %s", m.DestLabel)
		}
	}

	if !foundNewsletter || !foundOther {
		t.Errorf("did not find expected newsletter and other moves: newsletter=%v, other=%v", foundNewsletter, foundOther)
	}
}

func TestResolveArchiveTargetGmailFallback(t *testing.T) {
	tempDir := t.TempDir()

	configContent := `{
		"accounts": [
			{
				"name": "gmail-test",
				"type": "gmail",
				"received_folder": "INBOX"
			}
		]
	}`
	configPath := filepath.Join(tempDir, "config.json")
	if err := os.WriteFile(configPath, []byte(configContent), 0600); err != nil {
		t.Fatalf("failed to write dummy config: %v", err)
	}

	config := &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: tempDir}, Policy: cfg_g.Policy{ReceivedFolder: "INBOX"}}

	client := &mailclient.MockMailClient{
		Labels:           []string{"Inbox", "Spam", "Sent"},
		Cfg:              config,
		SystemFolderVals: map[label.Role]string{label.RoleArchive: "Archive"},
	}

	got, err := organize.ResolveArchiveTarget(client)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if got.String() != "Archive" {
		t.Errorf("expected archive target 'Archive', got %q", got)
	}
}

func TestResolveDraftsTarget(t *testing.T) {
	client := &mailclient.MockMailClient{
		Labels:         []string{"INBOX", "Drafts", "Sent"},
		BackendTypeVal: "jmap",
	}
	got, err := organize.ResolveDraftsTarget(client)
	if err != nil || got.String() != "Drafts" {
		t.Errorf("expected 'Drafts', got %q, err %v", got, err)
	}

	gmailClient := &mailclient.MockMailClient{
		Labels:           []string{"INBOX"},
		SystemFolderVals: map[label.Role]string{label.RoleDrafts: "DRAFTS"},
	}
	gotGmail, err := organize.ResolveDraftsTarget(gmailClient)
	if err != nil || gotGmail.String() != "DRAFTS" {
		t.Errorf("expected 'DRAFTS', got %q, err %v", gotGmail, err)
	}
}

func TestResolveSentTarget(t *testing.T) {
	client := &mailclient.MockMailClient{
		Labels:         []string{"INBOX", "Sent Items"},
		BackendTypeVal: "outlook",
	}
	got, err := organize.ResolveSentTarget(client)
	if err != nil || got.String() != "Sent Items" {
		t.Errorf("expected 'Sent Items', got %q, err %v", got, err)
	}

	gmailClient := &mailclient.MockMailClient{
		Labels:           []string{"INBOX"},
		SystemFolderVals: map[label.Role]string{label.RoleSent: "SENT"},
	}
	gotGmail, err := organize.ResolveSentTarget(gmailClient)
	if err != nil || gotGmail.String() != "SENT" {
		t.Errorf("expected 'SENT', got %q, err %v", gotGmail, err)
	}
}

func TestIsAuthoredFolder(t *testing.T) {
	// A backend where GetMatchingLabels fails with network error.
	failingClient := &mailclient.MockMailClient{
		FailOn:         map[string]error{"GetMatchingLabels": errors.New("network error")},
		BackendTypeVal: "jmap",
	}

	// Inbox, Spam, Trash must never query labels and return false immediately.
	for _, folder := range []string{"INBOX", "inbox", "Spam", "SPAM", "Trash", "trash"} {
		if organize.IsAuthoredFolder(failingClient, label.FromServer(folder)) {
			t.Errorf("IsAuthoredFolder(%q) = true, want false", folder)
		}
	}

	// A backend that declares its authored spellings must not query
	// labels and returns true for SENT and DRAFTS under any of them.
	gmailClient := &mailclient.MockMailClient{
		FailOn: map[string]error{"GetMatchingLabels": errors.New("network error")},
		CapabilitiesVal: mailclient.Capabilities{AuthoredFolderNames: []string{
			"Sent", "Sent Mail", "Draft", "Drafts",
			"[Gmail]/Sent", "[Gmail]/Sent Mail", "[Gmail]/Draft", "[Gmail]/Drafts",
			"[Google Mail]/Sent", "[Google Mail]/Sent Mail", "[Google Mail]/Draft", "[Google Mail]/Drafts",
		}},
	}
	for _, folder := range []string{"SENT", "sent", "DRAFT", "draft", "DRAFTS", "drafts",
		"Sent Mail", "[Gmail]/Sent Mail", "[Gmail]/Drafts", "[Google Mail]/Sent Mail", "[Google Mail]/Drafts"} {
		if !organize.IsAuthoredFolder(gmailClient, label.FromServer(folder)) {
			t.Errorf("Gmail IsAuthoredFolder(%q) = false, want true", folder)
		}
	}
	for _, folder := range []string{"[Gmail]/Trash", "[Gmail]/Spam", "[Gmail]/All Mail", "Sent Items"} {
		if organize.IsAuthoredFolder(gmailClient, label.FromServer(folder)) {
			t.Errorf("Gmail IsAuthoredFolder(%q) = true, want false", folder)
		}
	}
	if organize.IsAuthoredFolder(gmailClient, label.FromServer("INBOX")) {
		t.Error("Gmail IsAuthoredFolder(INBOX) = true, want false")
	}
	if organize.IsAuthoredFolder(gmailClient, label.FromServer("Work")) {
		t.Error("Gmail IsAuthoredFolder(Work) = true, want false")
	}

	// Normal client matching sent and drafts.
	normalClient := &mailclient.MockMailClient{
		Labels:         []string{"INBOX", "Sent", "Drafts", "Archive"},
		BackendTypeVal: "jmap",
	}
	if !organize.IsAuthoredFolder(normalClient, label.FromServer("Sent")) {
		t.Error("IsAuthoredFolder(Sent) = false, want true")
	}
	if !organize.IsAuthoredFolder(normalClient, label.FromServer("Drafts")) {
		t.Error("IsAuthoredFolder(Drafts) = false, want true")
	}
	// A server's Sent under another name, and a second Sent beside it, which
	// holds the owner's mail too; but not one nested somewhere.
	german := &mailclient.MockMailClient{
		Labels:           []string{"INBOX", "Gesendete Elemente", "Sent", "Lists/Sent"},
		SystemFolderVals: map[label.Role]string{label.RoleSent: "Gesendete Elemente"},
	}
	for folder, want := range map[string]bool{"Gesendete Elemente": true, "Sent": true, "Lists/Sent": false} {
		if got := organize.IsAuthoredFolder(german, label.FromServer(folder)); got != want {
			t.Errorf("IsAuthoredFolder(%s) = %v, want %v", folder, got, want)
		}
	}
	if organize.IsAuthoredFolder(normalClient, label.FromServer("Archive")) {
		t.Error("IsAuthoredFolder(Archive) = true, want false")
	}
}

// ResolveSpamTarget names the folder each backend's ReportSpam files into, so
// a move out of it can be named: a backend-fixed folder from its declared
// well-known names, the configured folder elsewhere, and none at all for a
// single-folder account.
func TestResolveSpamTarget(t *testing.T) {
	tests := []struct {
		name       string
		server     string
		caps       mailclient.Capabilities
		configured string
		want       string
		wantErr    bool
		wantErrMsg string
	}{
		{name: "fixed SPAM label", server: "SPAM",
			configured: "[Gmail]/Spam", want: "SPAM"},
		{name: "fixed Junk Email", server: "Junk Email",
			configured: "Junk", want: "Junk Email"},
		{name: "configured folder", configured: "Junk Mail", want: "Junk Mail"},
		{name: "default Spam", want: "Spam"},
		{name: "single folder", caps: mailclient.Capabilities{SingleFolder: true}, wantErr: true,
			wantErrMsg: label.NoSystemFolder(label.RoleSpam).Error()},
	}
	for _, tt := range tests {
		client := &mailclient.MockMailClient{CapabilitiesVal: tt.caps,
			SystemFolderVals: map[label.Role]string{label.RoleSpam: tt.server},
			Cfg:              &cfg_g.Config{Policy: cfg_g.Policy{SpamFolder: tt.configured}}}
		got, err := organize.ResolveSpamTarget(client)
		if (err != nil) != tt.wantErr {
			t.Fatalf("%s: err = %v, want error %v", tt.name, err, tt.wantErr)
		}
		if tt.wantErrMsg != "" && err.Error() != tt.wantErrMsg {
			t.Errorf("%s: err = %q, want %q", tt.name, err, tt.wantErrMsg)
		}
		if got.String() != tt.want {
			t.Errorf("%s (%q): got %q, want %q", tt.name, tt.configured, got, tt.want)
		}
	}
}
