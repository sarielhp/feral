package cachedir

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReserved(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{"outbox", true},
		{"drafts", true},
		{"watcher", true},
		{"mbox_views", true},
		{"Outbox", true},
		{"DRAFTS", true},
		{"Watcher", true},
		{"MBox_Views", true},
		{"inbox", false},
		{"work", false},
		{"outbox2", false},
		{"my_outbox", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := Reserved(tc.name); got != tc.want {
			t.Errorf("Reserved(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCheckOwned(t *testing.T) {
	root := t.TempDir()

	if err := CheckOwned("", At(filepath.Join(root, "acct"))); err == nil {
		t.Error("CheckOwned with empty root returned nil")
	}
	if err := CheckOwned(root, Account{}); err == nil {
		t.Error("CheckOwned with zero account returned nil")
	}
	if err := CheckOwned(root, At(filepath.Join(root, "sub", "acct"))); err == nil {
		t.Error("CheckOwned accepted nested account directory")
	}
	if err := CheckOwned(root, At(filepath.Join(t.TempDir(), "acct"))); err == nil {
		t.Error("CheckOwned accepted account outside root")
	}
	for _, name := range []string{"outbox", "drafts", "watcher", "mbox_views"} {
		if err := CheckOwned(root, ForAccount(root, name)); err == nil {
			t.Errorf("CheckOwned accepted reserved name %q", name)
		}
	}

	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatalf("mkdir real: %v", err)
	}
	link := filepath.Join(root, "linked")
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := CheckOwned(root, At(link)); err == nil {
		t.Error("CheckOwned accepted symlinked account cache")
	}

	fresh := ForAccount(root, "fresh")
	if err := CheckOwned(root, fresh); err != nil {
		t.Errorf("CheckOwned rejected non-existent isolated cache: %v", err)
	}
	if err := os.MkdirAll(fresh.Path(), 0o755); err != nil {
		t.Fatalf("mkdir fresh: %v", err)
	}
	if err := CheckOwned(root, fresh); err != nil {
		t.Errorf("CheckOwned rejected existing isolated cache: %v", err)
	}
}

func TestAccountAccessors(t *testing.T) {
	root := t.TempDir()
	if got := ForAccount(root, "").Path(); got != filepath.Join(root, "default") {
		t.Errorf(`ForAccount(root, "").Path() = %q`, got)
	}
	if got := ForAccount(root, "Acct").Path(); got != filepath.Join(root, "acct") {
		t.Errorf(`ForAccount(root, "Acct").Path() = %q`, got)
	}
	if got := ForAccount(root, "Corp.Com").Path(); got != filepath.Join(root, "corp~2e~com") {
		t.Errorf(`ForAccount(root, "Corp.Com").Path() = %q`, got)
	}

	explicit := At(filepath.Join(root, "explicit"))
	if explicit.Path() != filepath.Join(root, "explicit") {
		t.Errorf("At(...).Path() = %q", explicit.Path())
	}
	if explicit.String() != explicit.Path() {
		t.Errorf("String() = %q, want %q", explicit.String(), explicit.Path())
	}
	if explicit.IsZero() {
		t.Error("At(...).IsZero() = true")
	}
	if !(Account{}).IsZero() {
		t.Error("zero Account.IsZero() = false")
	}
	if (Account{}).Path() != "" || (Account{}).String() != "" {
		t.Error("zero Account path/string is non-empty")
	}
	if !At("").IsZero() {
		t.Error("At(\"\").IsZero() = false")
	}
}

func FuzzSanitizeExactInjective(f *testing.F) {
	f.Add("corp.com", "corp_com")
	f.Add("a~b", "a~7e~b")
	f.Add("INBOX", "inbox")
	f.Add("שלום", "a/b")
	f.Add("", "a/b")
	f.Add("\xc1", "\xb5")
	f.Add("\xc1", "\xef\xbf\xbd")

	f.Fuzz(func(t *testing.T, a, b string) {
		if a != b && SanitizeExact(a) == SanitizeExact(b) {
			t.Fatalf("SanitizeExact collision for distinct inputs %q and %q: %q", a, b, SanitizeExact(a))
		}
		for _, out := range []string{SanitizeExact(a), SanitizeName(a)} {
			for _, r := range out {
				if !safeRune(r) {
					t.Fatalf("unsafe rune %q in sanitized output %q for input %q", r, out, a)
				}
			}
		}
	})
}

func safeRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') || r == '_' || r == '~' || r == '-'
}
