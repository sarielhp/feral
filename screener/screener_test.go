package screener

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/contacts"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/fileformat"
)

// screenerSources is one account with a sender in every place a known
// sender can come from, all on reserved example domains.
func screenerSources() Sources {
	cfg := &cfg_g.Config{
		MyEmails: []string{"Me@Example.com"},
		Accounts: []cfg_acc.AccountConfig{{
			Name: "work", UserEmail: "Work@Example.com", Username: "login@example.com",
		}},
	}
	acc := cfg_acc.AccountConfig{
		Name:            "work",
		Type:            "jmap",
		UserEmail:       "work@example.com",
		Username:        "login@example.com",
		Aliases:         []string{"nickname", "alias-addr@Example.com"},
		Whitelist:       []string{"white@Example.com", "@white-domain.example"},
		Blacklist:       []string{"black@Example.com", "@black-domain.example"},
		ApprovedSenders: []string{"Approved@Example.com", "Bob <tagged+tag@Example.com>", "@approved-domain.example"},
		Rules: []cfg_acc.Rule{
			{Sender: "rule@Example.com", Label: "Rules"},
			{Sender: "@rule-domain.example", Label: "Rules"},
			{Subject: "[list]", Label: "Lists"},
		},
	}
	book := &contacts.Book{Contacts: []contacts.Contact{{
		Name:   "A Contact",
		Emails: []string{"Contact@Example.com", "contact-extra@example.com"},
	}}}
	history := &contacts.HistoryBook{Entries: []contacts.ScoredContact{{
		Contact: contacts.Contact{Emails: []string{"History@Example.com", "history-extra@example.com"}},
	}}}
	return Sources{Config: cfg, Account: acc, Book: book, History: history}
}

func TestKnownSenders(t *testing.T) {
	set := NewKnownSet(screenerSources())
	cases := []struct {
		name, addr, subject string
		want                bool
	}{
		{"a stranger", "stranger@example.com", "hi", false},
		{"case is folded", "STRANGER@EXAMPLE.COM", "hi", false},
		{"known in any case", "WHITE@EXAMPLE.COM", "hi", true},
		{"display name is ignored", "Anyone <white@example.com>", "hi", true},
		{"surrounding space", "  white@example.com  ", "hi", true},
		{"a plus tag is not folded", "white+tag@example.com", "hi", false},
		{"a tagged address listed tagged", "tagged+tag@example.com", "hi", true},
		{"the untagged form of a tagged entry", "tagged@example.com", "hi", false},
		{"my_emails", "me@example.com", "hi", true},
		{"the account's user_email", "work@example.com", "hi", true},
		{"the account's login", "login@example.com", "hi", true},
		{"an alias that is an address", "alias-addr@example.com", "hi", true},
		{"an alias that is a nickname", "nickname", "hi", false},
		{"whitelist", "white@example.com", "hi", true},
		{"whitelist domain", "anyone@white-domain.example", "hi", true},
		{"below a whitelist domain", "anyone@sub.white-domain.example", "hi", false},
		{"blacklist", "black@example.com", "hi", true},
		{"blacklist domain", "anyone@black-domain.example", "hi", true},
		{"a contact", "contact@example.com", "hi", true},
		{"a contact's other address", "contact-extra@example.com", "hi", true},
		{"history", "history@example.com", "hi", true},
		{"history's other address", "history-extra@example.com", "hi", true},
		{"a sender rule", "rule@example.com", "hi", true},
		{"a rule domain", "anyone@rule-domain.example", "hi", true},
		{"a subject rule", "stranger@example.com", "[list] weekly", true},
		{"the subject rule's sender, other subject", "stranger@example.com", "hello", false},
		{"an approved sender", "approved@example.com", "hi", true},
		{"approved is exact, no domain entries", "anyone@approved-domain.example", "hi", false},
		{"empty", "", "hi", false},
		{"not an address", "not an address", "hi", false},
		{"a placeholder", "[Error]", "hi", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := set.Known(tc.addr, tc.subject); got != tc.want {
				t.Errorf("Known(%q, %q) = %v, want %v", tc.addr, tc.subject, got, tc.want)
			}
			if got := Known(screenerSources(), tc.addr, tc.subject); got != tc.want {
				t.Errorf("Known(sources, %q) = %v, want %v", tc.addr, got, tc.want)
			}
		})
	}
}

// Mail with a List-Id is never screened, whoever sent it; an unknown
// sender without one is not known.
func TestKnownMessageNeverScreensListMail(t *testing.T) {
	set := NewKnownSet(screenerSources())
	list := &email.Email{FromEmail: "stranger@example.com", Subject: "hi", ListID: "dev.lists.example.org"}
	if !set.KnownMessage(list) {
		t.Error("list mail from a stranger was not treated as known")
	}
	plain := &email.Email{FromEmail: "stranger@example.com", Subject: "hi"}
	if set.KnownMessage(plain) {
		t.Error("plain mail from a stranger was treated as known")
	}
	known := &email.Email{FromEmail: "white@example.com", Subject: "hi"}
	if !set.KnownMessage(known) {
		t.Error("mail from a whitelisted sender was not treated as known")
	}
	if !set.KnownMessage(nil) {
		t.Error("no message at all was treated as unknown")
	}
}

// screenerConfig is a config in temp directories: configDir holds the
// contacts book and the account's approved senders, cacheRoot the history.
func screenerConfig(t *testing.T) (*cfg_g.Config, string, string) {
	t.Helper()
	configDir, cacheRoot := t.TempDir(), t.TempDir()
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{ConfigDir: configDir, CacheRoot: cacheRoot}}
	return cfg, configDir, cacheRoot
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := dirlock.AtomicWrite(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadKnownSetReadsTheFilesOnce(t *testing.T) {
	cfg, configDir, cacheRoot := screenerConfig(t)
	writeFile(t, filepath.Join(configDir, "contacts.json"),
		`{"contacts":[{"name":"A","emails":["from-book@example.com"]}],"updated":"2026-01-01T00:00:00Z"}`)
	writeFile(t, filepath.Join(cacheRoot, "suggested_contacts.json"),
		`{"updated":"2026-01-01T00:00:00Z","entries":[{"emails":["from-history@example.com"]}]}`)
	approvedPath, err := ApprovedPath(configDir, "work")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, approvedPath, `{"format":1,"approved_senders":["from-approved@example.com"]}`)

	acc := cfg_acc.AccountConfig{Name: "work", Type: "jmap",
		ApprovedSenders: []string{"already-loaded@example.com"}}
	set, err := LoadKnownSet(cfg, acc)
	if err != nil {
		t.Fatalf("LoadKnownSet: %v", err)
	}
	if set.FailOpen() {
		t.Fatal("a clean load fails open")
	}
	for _, addr := range []string{"from-book@example.com", "from-history@example.com",
		"from-approved@example.com", "already-loaded@example.com"} {
		if !set.Known(addr, "hi") {
			t.Errorf("%s is not known after loading its file", addr)
		}
	}
	if set.Known("stranger@example.com", "hi") {
		t.Error("a stranger is known")
	}
}

// A contacts, history or approved file that cannot be read makes every
// sender known and says so: never hide mail because a list is unreadable.
func TestLoadKnownSetFailsOpenOnDamagedFiles(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, cfg *cfg_g.Config, configDir, cacheRoot string)
	}{
		{"damaged contacts", func(t *testing.T, _ *cfg_g.Config, configDir, _ string) {
			writeFile(t, filepath.Join(configDir, "contacts.json"), `{not json`)
		}},
		{"damaged history", func(t *testing.T, _ *cfg_g.Config, _, cacheRoot string) {
			writeFile(t, filepath.Join(cacheRoot, "suggested_contacts.json"), `{not json`)
		}},
		{"damaged approved senders", func(t *testing.T, _ *cfg_g.Config, configDir, _ string) {
			path, err := ApprovedPath(configDir, "work")
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, `{not json`)
		}},
		{"approved senders from a newer build", func(t *testing.T, _ *cfg_g.Config, configDir, _ string) {
			path, err := ApprovedPath(configDir, "work")
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, `{"format":99,"approved_senders":[]}`)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, configDir, cacheRoot := screenerConfig(t)
			tc.setup(t, cfg, configDir, cacheRoot)
			set, err := LoadKnownSet(cfg, cfg_acc.AccountConfig{Name: "work", Type: "jmap"})
			if err == nil {
				t.Fatal("a damaged file was not reported")
			}
			if !set.FailOpen() {
				t.Error("the set does not fail open")
			}
			if !set.Known("stranger@example.com", "hi") {
				t.Error("a stranger is screened on an unreadable list")
			}
		})
	}
}

func TestLoadKnownSetNewerApprovedIsTooNew(t *testing.T) {
	cfg, configDir, _ := screenerConfig(t)
	path, err := ApprovedPath(configDir, "work")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, `{"format":99,"approved_senders":[]}`)
	_, err = LoadKnownSet(cfg, cfg_acc.AccountConfig{Name: "work", Type: "jmap"})
	var tooNew *fileformat.TooNewError
	if !errors.As(err, &tooNew) {
		t.Errorf("a newer approved_senders = %v, want a TooNewError", err)
	}
}
