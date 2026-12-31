package cfg_g

import (
	"path/filepath"

	"github.com/sarielhp/feral/cfg_acc"
)

// ReloadAccounts reads the accounts afresh from configDir, their lists and
// rules with them, for a run that outlives a change made by another. It writes
// nothing, and refuses while an account rename is unfinished, as a load does.
func ReloadAccounts(configDir string) ([]cfg_acc.AccountConfig, error) {
	if err := checkNoPendingRename(configDir); err != nil {
		return nil, err
	}
	fc, err := LoadConfigFile(filepath.Join(configDir, "config.json"))
	if err != nil {
		return nil, err
	}
	if fc.Accounts == nil {
		return nil, nil
	}
	markDefault(*fc.Accounts, fc.DefaultAccount)
	return *fc.Accounts, nil
}
