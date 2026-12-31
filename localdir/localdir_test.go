package localdir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPathWithDownloadDir(t *testing.T) {
	downloadDir := t.TempDir()
	got := Path(downloadDir, "sigs")
	want := filepath.Join(downloadDir, "sigs")
	if got != want {
		t.Fatalf("Path(%q, %q) = %q, want %q", downloadDir, "sigs", got, want)
	}
}

func TestPathFallsBackToHome(t *testing.T) {
	t.Run("fresh home uses feral", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		got := Path("", "sigs")
		want := filepath.Join(home, ".cache", "feral", "sigs")
		if got != want {
			t.Fatalf("Path(\"\", %q) = %q, want %q", "sigs", got, want)
		}
	})

	t.Run("legacy cache dir uses mail_cli", func(t *testing.T) {
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".cache", "mail_cli"), 0o755); err != nil {
			t.Fatalf("mkdir legacy cache: %v", err)
		}
		t.Setenv("HOME", home)
		got := Path("", "sigs")
		want := filepath.Join(home, ".cache", "mail_cli", "sigs")
		if got != want {
			t.Fatalf("Path(\"\", %q) = %q, want %q", "sigs", got, want)
		}
	})
}

func TestPathWithoutHome(t *testing.T) {
	t.Setenv("HOME", "")
	got := Path("", "sigs")
	if filepath.Base(got) != "sigs" {
		t.Fatalf("Path(\"\", \"sigs\") = %q, want basename sigs", got)
	}
}
