package mailops

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

func TestBackendTypes(t *testing.T) {
	got := BackendTypes()
	want := []string{"gmail", "imap", "jmap", "mbox", "outlook"}
	if !slices.IsSorted(got) {
		t.Errorf("BackendTypes() = %v, want sorted", got)
	}
	if !slices.Equal(got, want) {
		t.Errorf("BackendTypes() = %v, want %v", got, want)
	}
}

func TestLookupBackend_RegisteredAndCaseInsensitive(t *testing.T) {
	tests := []struct {
		accType string
	}{
		{accType: "gmail"},
		{accType: "GMAIL"},
		{accType: "Gmail"},
		{accType: "jmap"},
		{accType: "JMAP"},
		{accType: "outlook"},
		{accType: "Outlook"},
		{accType: "mbox"},
		{accType: "MBOX"},
		{accType: "mBoX"},
		{accType: "imap"},
		{accType: "IMAP"},
		{accType: "Imap"},
	}
	for _, tc := range tests {
		t.Run(tc.accType, func(t *testing.T) {
			spec, ok := lookupBackend(tc.accType)
			if !ok {
				t.Fatalf("lookupBackend(%q) is not registered", tc.accType)
			}
			if spec.newClient == nil {
				t.Errorf("lookupBackend(%q).newClient is nil", tc.accType)
			}
		})
	}
}

func TestLookupBackend_Unknown(t *testing.T) {
	for _, accType := range []string{"pop3", "", "gmail2"} {
		if spec, ok := lookupBackend(accType); ok {
			t.Errorf("lookupBackend(%q) = %+v, true; want not found", accType, spec)
		}
	}
}

func TestInstantiateBackendClient_UnknownType(t *testing.T) {
	tests := []struct {
		accType string
		want    string
	}{
		{accType: "pop3", want: `unsupported account type: "pop3"`},
		{accType: "Csv", want: `unsupported account type: "Csv"`},
		{accType: "", want: `unsupported account type: ""`},
	}
	for _, tc := range tests {
		t.Run(tc.accType, func(t *testing.T) {
			acc := cfg_acc.AccountConfig{Name: "personal", Type: tc.accType}
			client, err := InstantiateBackendClient(acc, &cfg_g.Config{}, nil)
			if client != nil {
				t.Errorf("client = %v, want nil for an unknown type", client)
			}
			if err == nil || err.Error() != tc.want {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestInstantiateBackendClient_CaseInsensitive(t *testing.T) {
	for _, accType := range []string{"gmail", "GMAIL", "jmap", "JMAP", "outlook", "Outlook", "imap", "IMAP"} {
		t.Run(accType, func(t *testing.T) {
			acc := cfg_acc.AccountConfig{Name: "personal", Type: accType}
			client, err := InstantiateBackendClient(acc, &cfg_g.Config{}, nil)
			if err != nil {
				t.Fatalf("InstantiateBackendClient(%q) err = %v, want nil", accType, err)
			}
			if client == nil {
				t.Errorf("InstantiateBackendClient(%q) client is nil", accType)
			}
		})
	}
}

func TestInstantiateBackendClient_Mbox(t *testing.T) {
	mboxPath := filepath.Join(t.TempDir(), "inbox.mbox")
	if err := os.WriteFile(mboxPath, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	acc := cfg_acc.AccountConfig{Name: "local", Type: "MBOX", Path: mboxPath}
	client, err := InstantiateBackendClient(acc, &cfg_g.Config{}, nil)
	if err != nil {
		t.Fatalf("InstantiateBackendClient(mbox) err = %v, want nil", err)
	}
	if client == nil {
		t.Fatal("InstantiateBackendClient(mbox) client is nil")
	}

	missing := cfg_acc.AccountConfig{Name: "local", Type: "mbox"}
	_, wantErr := missing.MboxPath()
	client, err = InstantiateBackendClient(missing, &cfg_g.Config{}, nil)
	if client != nil {
		t.Errorf("client = %v, want nil when the mbox path is missing", client)
	}
	if err == nil || err.Error() != wantErr.Error() {
		t.Errorf("err = %v, want the unchanged MboxPath error %q", err, wantErr)
	}
}

func checkTokenFilePairs(t *testing.T, configDir string, got []string) {
	t.Helper()
	if len(got)%2 != 0 {
		t.Fatalf("TokenFiles = %v, want pairs of a path and its .prev", got)
	}
	for i := 0; i < len(got); i += 2 {
		if got[i+1] != got[i]+".prev" {
			t.Errorf("TokenFiles pair %d = %q, %q; want second to be first + .prev", i/2, got[i], got[i+1])
		}
		if dir := filepath.Dir(got[i]); dir != configDir {
			t.Errorf("TokenFiles pair %d = %q, want it under %q", i/2, got[i], configDir)
		}
	}
}

func TestTokenFiles(t *testing.T) {
	// Account type to how many token-file paths it has (current and
	// legacy name, each with its .prev).
	tests := map[string]int{
		"gmail":   4,
		"GMAIL":   4,
		"outlook": 6,
		"jmap":    0,
		"imap":    0,
		"mbox":    0,
		"unknown": 0,
	}
	for accType, wantLen := range tests {
		t.Run(accType, func(t *testing.T) {
			configDir := t.TempDir()
			acc := cfg_acc.AccountConfig{Name: "personal", Type: accType}
			got := TokenFiles(configDir, acc)
			if got == nil {
				t.Fatalf("TokenFiles(%q) = nil, want an empty non-nil slice", accType)
			}
			if len(got) != wantLen {
				t.Fatalf("TokenFiles(%q) = %v, want %d paths", accType, got, wantLen)
			}
			checkTokenFilePairs(t, configDir, got)
		})
	}
}

func TestTokenPath_NoTokenBackends(t *testing.T) {
	configDir := t.TempDir()
	for _, accType := range []string{"jmap", "JMAP", "mbox", "imap", "IMAP", "unknown", ""} {
		acc := cfg_acc.AccountConfig{Name: "personal", Type: accType}
		path, err := TokenPath(configDir, acc)
		if err != nil || path != "" {
			t.Errorf("TokenPath(%q) = %q, %v; want \"\", nil", accType, path, err)
		}
	}
}

func TestTokenPath_GmailAndOutlook(t *testing.T) {
	configDir := t.TempDir()
	gmailAcc := cfg_acc.AccountConfig{Name: "personal", Type: "GMAIL"}
	got, err := TokenPath(configDir, gmailAcc)
	if err != nil {
		t.Fatalf("TokenPath(gmail) err = %v, want nil", err)
	}
	if want := filepath.Join(configDir, "token_personal.json"); got != want {
		t.Errorf("TokenPath(gmail) = %q, want %q", got, want)
	}

	outlookAcc := cfg_acc.AccountConfig{Name: "personal", Type: "Outlook"}
	got, err = TokenPath(configDir, outlookAcc)
	if err != nil {
		t.Fatalf("TokenPath(outlook) err = %v, want nil", err)
	}
	if dir := filepath.Dir(got); dir != configDir {
		t.Errorf("TokenPath(outlook) = %q, want it under %q", got, configDir)
	}
	if base := filepath.Base(got); base == "" || base == "." {
		t.Errorf("TokenPath(outlook) = %q, want a token file name", got)
	}
}

// An imap account is wrapped read-only by the factory even when its
// read_only setting is false: the backend writes nothing in version 1,
// so no configuration can make it writable.
func TestNewMailClientIMAPAlwaysReadOnly(t *testing.T) {
	acc := cfg_acc.AccountConfig{
		Name: "imap1", Type: "imap", ReadOnly: false,
		Username: "user@example.com", Password: "secret", IMAPHost: "imap.example.com:993",
	}
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir()}}
	client, err := NewMailClient(acc, cfg, report.Discard())
	if err != nil {
		t.Fatalf("NewMailClient(imap) err = %v, want nil (building a client dials nothing)", err)
	}
	if !mailclient.Refuses(client) {
		t.Error("an imap client does not refuse server changes; the factory must wrap it read-only")
	}
	if _, err := client.UploadRawEmail([]byte("x"), label.FromServer("INBOX")); !errors.Is(err, mailclient.ErrReadOnlyOperationBlocked) {
		t.Errorf("UploadRawEmail through the factory stack = %v, want ErrReadOnlyOperationBlocked", err)
	}
	if caps := client.Capabilities(); !caps.IDsChangeOnMove {
		t.Errorf("Capabilities().IDsChangeOnMove = false through the factory stack, want true")
	}
}
