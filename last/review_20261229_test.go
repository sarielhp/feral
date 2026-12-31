package last

import (
	"bytes"
	"errors"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

func TestReviewDec29LastAllFailed(t *testing.T) {
	cfg := &cfg_g.Config{AccountCache: cachedir.At(t.TempDir())}
	unavailable := errors.New("unavailable")
	m := &mailclient.MockMailClient{Cfg: cfg, LabelItems: []cfg_acc.Item{{Name: "Inbox"}}, FailOn: map[string]error{"FetchLatestAccountEmails": unavailable, "FetchAndDownloadEmails": unavailable}}
	var b bytes.Buffer
	if err := Perform(Options{JSON: true}, &b, report.Discard(), m, cfg, 5); err == nil {
		t.Fatalf("all fetches failed, success with %q", b.String())
	}
}
