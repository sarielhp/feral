package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
)

// A sender with a rule already -- mail filed in a folder -- used to keep it
// when blocked from the command line, so the "blocked" mail went on arriving
// there; the TUI's block pointed the rule at the spam folder.
func TestBlock_RetargetsTheSendersRule(t *testing.T) {
	session, configPath, _ := setupTestBlockSession(t)
	flagBlockTrash = false
	fc, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	(*fc.Accounts)[0].Rules = []cfg_acc.Rule{{Sender: "Shop@example.com", Label: "Shopping", Exported: true}}
	if err = cfg_g.SaveConfigFile(configPath, fc); err != nil {
		t.Fatal(err)
	}
	if err = whitelistOrBlacklist(session, "blacklistadd", []string{"shop@example.com"}); err != nil {
		t.Fatal(err)
	}
	fc, err = cfg_g.LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	rules := (*fc.Accounts)[0].Rules
	if len(rules) != 1 || rules[0].Label != "SpamLearn" || rules[0].Exported {
		t.Errorf("rules = %+v, want the one rule filing in SpamLearn, to be exported again", rules)
	}
}

// Without a trash folder there is nowhere to file the mail, so nothing is
// recorded: a rule naming a made-up "Trash" used to be written.
func TestBlock_NoTrashFolderWritesNothing(t *testing.T) {
	session, configPath, acctDir := setupTestBlockSession(t)
	session.Deps.Organize = stubOrganize{ResolveTrashTargetFn: func(mailclient.MailClient) (string, error) {
		return "", errors.New("no trash folder")
	}}
	mock := &mailclient.MockMailClient{Labels: []string{"INBOX"}}
	useBlockMock(session, acctDir, mock)
	raw := "From: Bot <bot@vendor.example>\nSubject: Offer\nMessage-ID: <n1@vendor.example>\n\nBuy"
	if err := msg.Store(cachedir.At(acctDir), "n1", []byte(raw), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.Add(cachedir.At(acctDir), "INBOX", "n1"); err != nil {
		t.Fatal(err)
	}
	if err := blockByIDs(session, []string{"n1"}, true, false); err == nil {
		t.Error("a block with no trash folder reported success")
	}
	fc, err := cfg_g.LoadConfigFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if rules := (*fc.Accounts)[0].Rules; len(rules) != 0 || len(mock.MovedEmails) != 0 {
		t.Errorf("rules %+v, moves %+v; want neither", rules, mock.MovedEmails)
	}
}
