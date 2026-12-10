package cli

import (
	"bytes"
	"encoding/json"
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
	"github.com/sarielhp/feral/mailclient"
)

// listRuleSession is a session over a temp config and cache holding msgs
// (id -> raw) indexed in INBOX, for the add-list tests.
func listRuleSession(t *testing.T, msgs map[string]string) (*Session, string, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	tempDir := t.TempDir()
	downloadDir := filepath.Join(tempDir, "cache")
	if err := os.MkdirAll(downloadDir, 0o755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(tempDir, "config.json")
	fc := &cfg_g.FileConfig{
		Accounts: &[]cfg_acc.AccountConfig{
			{Name: "default", Type: "gmail", Username: "user@example.com", SpamLearn: "Spam"},
		},
	}
	data, err := json.Marshal(fc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	acct := cachedir.ForAccount(downloadDir, "default")
	for id, raw := range msgs {
		if err := msg.Store(acct, email.ID(id), []byte(raw), time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := folderindex.Add(acct, "INBOX", email.ID(id)); err != nil {
			t.Fatal(err)
		}
	}
	config := &cfg_g.Config{SelectedAccount: "default", Paths: cfg_g.Paths{ConfigDir: tempDir, CacheRoot: downloadDir}}
	var out, status bytes.Buffer
	session := &Session{
		Config: config,
		Out:    &out,
		Err:    &status,
		Deps: Deps{
			Clients: stubClients{
				ForSelectedFn: func(_ *cfg_g.Config) (mailclient.MailClient, error) {
					return &mockMailClient{}, nil
				},
			},
		},
	}
	return session, configPath, &out, &status
}

func storedRules(t *testing.T, configPath string) []cfg_acc.Rule {
	t.Helper()
	loaded, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	return (*loaded.Accounts)[0].Rules
}

func TestAddListRuleByID(t *testing.T) {
	session, configPath, _, _ := listRuleSession(t, nil)
	if err := addListRuleToConfig(session, "Dev List <DEV.LISTS.EXAMPLE.ORG>", "Lists/Dev"); err != nil {
		t.Fatalf("addListRuleToConfig: %v", err)
	}
	rules := storedRules(t, configPath)
	if len(rules) != 1 || rules[0].List != "dev.lists.example.org" || rules[0].Label != "Lists/Dev" {
		t.Fatalf("rules = %+v, want one normalized list rule -> Lists/Dev", rules)
	}
}

func TestAddListRuleFromCachedMessage(t *testing.T) {
	raw := "From: Dev <dev@example.com>\r\nSubject: build\r\nList-Id: Developers <dev.lists.example.org>\r\n\r\nbody\r\n"
	session, configPath, _, _ := listRuleSession(t, map[string]string{"listmsg1": raw})
	if err := addListRuleToConfig(session, "listmsg1", "Lists/Dev"); err != nil {
		t.Fatalf("addListRuleToConfig by message: %v", err)
	}
	rules := storedRules(t, configPath)
	if len(rules) != 1 || rules[0].List != "dev.lists.example.org" {
		t.Fatalf("rules = %+v, want the message's List-Id", rules)
	}
}

func TestAddListRuleFromMessageWithoutListID(t *testing.T) {
	raw := "From: Dev <dev@example.com>\r\nSubject: build\r\n\r\nbody\r\n"
	session, configPath, _, _ := listRuleSession(t, map[string]string{"plainmsg1": raw})
	err := addListRuleToConfig(session, "plainmsg1", "Lists/Dev")
	if err == nil || !strings.Contains(err.Error(), "has no List-Id") {
		t.Fatalf("err = %v, want a refusal naming the missing List-Id", err)
	}
	if rules := storedRules(t, configPath); len(rules) != 0 {
		t.Fatalf("rules = %+v, want none saved", rules)
	}
}

func TestRuleListAndRmListRule(t *testing.T) {
	session, configPath, out, _ := listRuleSession(t, nil)
	if err := addListRuleToConfig(session, "dev.lists.example.org", "Lists/Dev"); err != nil {
		t.Fatal(err)
	}
	if err := addListRuleToConfig(session, "ops.lists.example.org", "Lists/Ops"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := listRules(session); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, "list dev.lists.example.org -> Lists/Dev") ||
		!strings.Contains(got, "list ops.lists.example.org -> Lists/Ops") {
		t.Errorf("rule list output = %q, want both list rules named by list", got)
	}
	if listing := ruleListing(storedRules(t, configPath)); len(listing) != 2 || listing[0].List != "dev.lists.example.org" {
		t.Errorf("json listing = %+v, want the list field populated", listing)
	}
	// Two lists are two rules: tidy must not dedupe one into the other.
	if kept, removed := dedupeRules(&bytes.Buffer{}, storedRules(t, configPath), false); removed != 0 || len(kept) != 2 {
		t.Errorf("dedupe kept %d removed %d, want both list rules kept", len(kept), removed)
	}

	// rm by list:<id>, case-insensitively, removes only that list's rule.
	if err := deleteRuleFromConfig(session, "list:DEV.LISTS.EXAMPLE.ORG", strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	rules := storedRules(t, configPath)
	if len(rules) != 1 || rules[0].List != "ops.lists.example.org" {
		t.Fatalf("rules after rm = %+v, want only the ops list rule", rules)
	}
}
