package gmail_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/backend/gmail"
	"github.com/sarielhp/feral/cfg_g"
)

func TestDecodeGmailRaw(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:    "Standard Base64URL no padding",
			input:   "SGVsbG8gV29ybGQ",
			want:    "Hello World",
			wantErr: false,
		},
		{
			name:    "Standard Base64URL with padding",
			input:   "SGVsbG8gV29ybGQ=",
			want:    "Hello World",
			wantErr: false,
		},
		{
			name:    "Standard Base64 with padding",
			input:   "SGVsbG8gV29ybGQ=",
			want:    "Hello World",
			wantErr: false,
		},
		{
			name:    "Base64 with newlines and spaces",
			input:   "SGVsbG8g\n V29ybGQ\r\n=",
			want:    "Hello World",
			wantErr: false,
		},
		{
			name:    "Base64 with URL characters",
			input:   "PDw_Pj4",
			want:    "<<?>>",
			wantErr: false,
		},
		{
			name:    "Base64 with standard slash character",
			input:   "PDw/Pj4=",
			want:    "<<?>>",
			wantErr: false,
		},
		{
			name:    "Invalid base64",
			input:   "!!!invalid!!!",
			want:    "",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotBytes, err := gmail.DecodeGmailRaw(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("gmail.DecodeGmailRaw() error = %v, wantErr = %v", err, tt.wantErr)
			}
			if !tt.wantErr && string(gotBytes) != tt.want {
				t.Errorf("decodeGmailRaw() got = %q, want = %q", string(gotBytes), tt.want)
			}
		})
	}
}

func TestGetTokenPathPreservesLegacyFile(t *testing.T) {
	tmpDir := t.TempDir()
	accName := "corp.com"
	cfg := &gmail.Config{SelectedAccount: cfg_g.AccountName(accName), Paths: cfg_g.Paths{ConfigDir: tmpDir}}

	oldPath := filepath.Join(tmpDir, "token_"+cfg_g.LegacySanitizeLabelForCache(accName)+".json")
	if err := os.WriteFile(oldPath, []byte(`{"access_token":"old-token"}`), 0600); err != nil {
		t.Fatalf("seeding old-sanitized token: %v", err)
	}

	newPath := gmail.GetTokenPath(cfg)
	if newPath == oldPath {
		t.Fatalf("test fixture invalid: %q sanitizes the same both ways", accName)
	}

	data, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatalf("unexpected token change at %q: %v", newPath, err)
	}
	if string(data) != `{"access_token":"old-token"}` {
		t.Errorf("legacy token changed: got %q", data)
	}
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Errorf("unexpected token change at %v", err)
	}
}
