package spam

import (
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
)

type mockSpamReporterClient struct {
	cfg             *cfg_g.Config
	reportSpamCalls int
	lastSourceLabel string
	lastIDs         []string
	err             error
}

// SystemFolder names the spam folder Spam, and no other.
func (m *mockSpamReporterClient) SystemFolder(role label.Role) (label.Folder, error) {
	if role == label.RoleSpam {
		return label.FromServer("Spam"), nil
	}
	return label.Folder{}, label.NoSystemFolder(role)
}

func (m *mockSpamReporterClient) Config() *cfg_g.Config {
	return m.cfg
}

func (m *mockSpamReporterClient) ReportSpam(messageIDs []email.ID, source label.Folder) error {
	m.reportSpamCalls++
	m.lastIDs = email.IDStrings(messageIDs)
	m.lastSourceLabel = source.String()
	return m.err
}

func TestRelocateMarkedSpam_AlreadyInSpam(t *testing.T) {
	testCases := []struct {
		name       string
		spamFolder string
		folderName string
	}{
		{
			name:       "Gmail standard spam folder",
			spamFolder: "[Gmail]/Spam",
			folderName: "[Gmail]/Spam",
		},
		{
			name:       "Gmail spam folder case variation",
			spamFolder: "[Gmail]/Spam",
			folderName: "[gmail]/spam",
		},
		{
			name:       "Outlook junk email folder",
			spamFolder: "Junk Email",
			folderName: "Junk Email",
		},
		{
			name:       "Generic spam literal fallback",
			spamFolder: "[Gmail]/Spam",
			folderName: "spam",
		},
		{
			name:       "Generic spam literal fallback capitalized",
			spamFolder: "Junk Email",
			folderName: "Spam",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &cfg_g.Config{
				Policy: cfg_g.Policy{SpamFolder: tc.spamFolder},
				Paths:  cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir()),
			}
			client := &mockSpamReporterClient{cfg: cfg}
			rep := report.Discard()

			err := relocateMarkedSpam(rep, client, cfg, "target123", "msg123", tc.folderName)
			if err != nil {
				t.Fatalf("relocateMarkedSpam returned unexpected error: %v", err)
			}
			if client.reportSpamCalls != 0 {
				t.Errorf("expected 0 calls to ReportSpam for folder %q, got %d", tc.folderName, client.reportSpamCalls)
			}
		})
	}
}

func TestRelocateMarkedSpam_NotInSpam(t *testing.T) {
	cfg := &cfg_g.Config{
		Policy: cfg_g.Policy{SpamFolder: "[Gmail]/Spam"},
		Paths:  cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir()),
	}
	client := &mockSpamReporterClient{cfg: cfg}
	rep := report.Discard()

	err := relocateMarkedSpam(rep, client, cfg, "target123", "msg123", "INBOX")
	if err != nil {
		t.Fatalf("relocateMarkedSpam returned unexpected error: %v", err)
	}
	if client.reportSpamCalls != 1 {
		t.Fatalf("expected 1 call to ReportSpam, got %d", client.reportSpamCalls)
	}
	if client.lastSourceLabel != "INBOX" {
		t.Errorf("expected source label INBOX, got %q", client.lastSourceLabel)
	}
	if len(client.lastIDs) != 1 || client.lastIDs[0] != "msg123" {
		t.Errorf("expected message ID msg123, got %v", client.lastIDs)
	}
}

func TestRelocateMarkedSpam_ReadOnly(t *testing.T) {
	cfg := &cfg_g.Config{
		Policy: cfg_g.Policy{SpamFolder: "[Gmail]/Spam"},
		Paths:  cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir()),
		ReadOnly: true,
	}
	client := &mockSpamReporterClient{cfg: cfg}
	rep := report.Discard()

	err := relocateMarkedSpam(rep, client, cfg, "target123", "msg123", "INBOX")
	if err != nil {
		t.Fatalf("unexpected error in read only mode: %v", err)
	}
	if client.reportSpamCalls != 0 {
		t.Errorf("expected no server calls in read only mode, got %d", client.reportSpamCalls)
	}
}

// listingSpamReporterClient can also list the server's folders, as every
// real client can.
type listingSpamReporterClient struct {
	mockSpamReporterClient
	folders []string
}

func (m *listingSpamReporterClient) GetMatchingLabels(string) ([]string, error) {
	return m.folders, nil
}

// TestRelocateMarkedSpam_NamesTheSourceAsTheServerSpellsIt: spam mark (and
// msg block, which marks through it) found the message under its folder-index
// key and reported it to the server as coming from that key, which names no
// folder for one such as "Lists/Vendor Mail".
func TestRelocateMarkedSpam_NamesTheSourceAsTheServerSpellsIt(t *testing.T) {
	cfg := &cfg_g.Config{
		Policy: cfg_g.Policy{SpamFolder: "Spam"},
		Paths:  cfg_g.Paths{CacheRoot: t.TempDir()}, AccountCache: cachedir.At(t.TempDir()),
	}
	client := &listingSpamReporterClient{
		mockSpamReporterClient: mockSpamReporterClient{cfg: cfg},
		folders:                []string{"INBOX", "Spam", "Lists/Vendor Mail"},
	}
	key := cfg_g.SanitizeLabelForCache("Lists/Vendor Mail")
	if err := relocateMarkedSpam(report.Discard(), client, cfg, "target123", "msg123", key); err != nil {
		t.Fatalf("relocateMarkedSpam: %v", err)
	}
	if client.lastSourceLabel != "Lists/Vendor Mail" {
		t.Errorf("source label = %q, want the server's %q", client.lastSourceLabel, "Lists/Vendor Mail")
	}
}
