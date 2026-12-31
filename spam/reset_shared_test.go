package spam

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/train"
)

// Resetting one account deleted the ledger all accounts share.
func TestResetForgetsOnlyThisAccountsTraining(t *testing.T) {
	dir, conf := t.TempDir(), t.TempDir()
	account := cachedir.At(dir)
	if err := msg.Store(account, "mine", []byte("Subject: x\r\n\r\ny"), time.Now()); err != nil {
		t.Fatal(err)
	}
	// Marked as spam, a message is no longer cached, only listed.
	if err := folderindex.Add(account, "Spam", "marked"); err != nil {
		t.Fatal(err)
	}
	if err := train.OpenOrEmpty(train.MessageIDPath(conf)).AddAll([]string{"mine", "marked", "theirs"}); err != nil {
		t.Fatal(err)
	}
	if err := ResetLearning(report.Discard(), &cfg_g.Config{AccountCache: account, Paths: cfg_g.Paths{ConfigDir: conf}}); err != nil {
		t.Fatal(err)
	}
	left := train.OpenOrEmpty(train.MessageIDPath(conf))
	if left.Has("mine") || left.Has("marked") || !left.Has("theirs") {
		t.Errorf("ledger holds %v, want only the other account's message", left.IDs())
	}
}
