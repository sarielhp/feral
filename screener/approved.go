package screener

import (
	"errors"
	"fmt"

	"github.com/sarielhp/feral/cfg_g"
)

// ErrNoConfigDir is an approved-senders list with no configuration
// directory to keep it in. It is never answered by falling back to $HOME.
var ErrNoConfigDir = errors.New("no configuration directory: cannot keep an approved-senders list")

// ApprovedPath is the account's approved-senders file: cfg_g's shared
// approved_senders.json in the account's settings directory. A rename
// moves that directory, file and all, so the list follows the account.
// An empty configDir is ErrNoConfigDir.
func ApprovedPath(configDir, account string) (string, error) {
	if configDir == "" {
		return "", ErrNoConfigDir
	}
	path := cfg_g.ApprovedSendersPath(configDir, account)
	if path == "" {
		return "", fmt.Errorf("%w: account %q", ErrNoConfigDir, account)
	}
	return path, nil
}

// LoadApproved reads the approved senders at path through cfg_g, the one
// reader of this shared file: a missing file is an empty list, and a
// damaged one, or one written by a newer build, is an error. Callers that
// build a knownSet from an account already loaded need no second read --
// the config load has folded the list into AccountConfig.ApprovedSenders.
func LoadApproved(path string) ([]string, error) {
	return cfg_g.LoadApprovedSenders(path)
}
