package spam

import (
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// Marking a message recorded the user's decision and then deleted it with the
// cached copy, so the next scan of Spam let the filter judge it again.
func TestMarkKeepsTheDecisionAfterTheMove(t *testing.T) {
	installVerdictBogofilter(t, "Ham, 0.01", 0)
	account := cachedir.At(t.TempDir())
	if err := msg.Store(account, "m1", []byte("Subject: buy\r\n\r\nnow\r\n"), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(account, "INBOX", []email.ID{"m1"}); err != nil {
		t.Fatal(err)
	}
	client := &mailclient.MockMailClient{Cfg: &cfg_g.Config{AccountCache: account, Paths: cfg_g.Paths{ConfigDir: t.TempDir()}}}
	if err := MarkByID(report.Discard(), client, client.Cfg, "m1"); err != nil {
		t.Fatal(err)
	}
	info, err := msg.GetInfo(account, "m1")
	if err != nil || info == nil || info.Override != msg.OverrideSpam {
		t.Errorf("after the move the record is %+v (%v), want one marked spam", info, err)
	}
}
