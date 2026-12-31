package runner

import (
	"reflect"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

// accountReload notices that the accounts were changed on disk while a watch
// runs. The watcher used to keep the accounts it started with, so a sender
// whitelisted, or a screener turned off, went on being screened until it was
// restarted -- which, for a watcher, may be weeks.
type accountReload struct {
	configDir string
	last      []cfg_acc.AccountConfig
}

// newAccountReload notes the accounts on disk now, so only a later change
// counts. A configuration that cannot be read now is compared with nothing.
func newAccountReload(configDir string) *accountReload {
	r := &accountReload{configDir: configDir}
	if configDir != "" {
		r.last, _ = cfg_g.ReloadAccounts(configDir)
	}
	return r
}

// changed returns the accounts when they differ from the last it read.
func (r *accountReload) changed() ([]cfg_acc.AccountConfig, bool, error) {
	if r.configDir == "" {
		return nil, false, nil
	}
	accounts, err := cfg_g.ReloadAccounts(r.configDir)
	if err != nil || len(accounts) == 0 || reflect.DeepEqual(accounts, r.last) {
		return nil, false, err
	}
	r.last = accounts
	return accounts, true, nil
}
