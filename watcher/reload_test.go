package watcher

import (
	"errors"
	"testing"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/mailclient"
)

// A change of the configuration reaches a running watch at its next poll, and
// the clients built from the old one are dropped. One that cannot be used, or
// no longer has the account watched, changes nothing.
func TestReloadedTakesUpAChangedConfiguration(t *testing.T) {
	client := newMock(nil, nil)
	started := []cfg_acc.AccountConfig{{Name: "work", Type: "jmap"}}
	fresh := []cfg_acc.AccountConfig{{Name: "work", Type: "jmap", Screener: true}, {Name: "added", Type: "jmap"}}
	for name, tc := range map[string]struct {
		changed bool
		err     error
		only    string
		want    int // accounts polled next
		cached  int // clients kept
	}{
		"unchanged":           {want: 1, cached: 1},
		"changed":             {changed: true, want: 2},
		"unreadable":          {err: errors.New("damaged"), want: 1, cached: 1},
		"the account is gone": {changed: true, only: "home", want: 1, cached: 1},
	} {
		t.Run(name, func(t *testing.T) {
			rep := &recordingReporter{}
			deps := testDeps(t, client, rep)
			deps.clients = &clientCache{clients: map[string]mailclient.Reader{"work": client}}
			deps.Reload = func() (bool, error) {
				if tc.changed {
					deps.Config.Accounts = fresh
				}
				return tc.changed, tc.err
			}
			got := deps.reloaded(rep, Options{Account: tc.only}, started)
			if len(got) != tc.want || len(deps.clients.clients) != tc.cached {
				t.Errorf("polls %d accounts with %d cached clients, want %d and %d", len(got), len(deps.clients.clients), tc.want, tc.cached)
			}
		})
	}
}
