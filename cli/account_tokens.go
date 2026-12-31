package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sarielhp/feral/app"
	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
)

func cleanupAccountToken(session *Session, configPath string, targetAcc *cfg_acc.AccountConfig) error {
	dir := filepath.Dir(configPath)
	paths := session.accounts().TokenFiles(dir, *targetAcc)
	if len(paths) == 0 {
		current, err := session.accounts().TokenPath(dir, *targetAcc)
		if err != nil && !errors.Is(err, ErrNotConfigured) {
			return err
		}
		if current != "" {
			paths = []string{current, current + setAsideSuffix}
		}
	}
	var failed []error
	for _, p := range paths {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// setAsideSuffix names a token moved out of the way while a login runs.
const setAsideSuffix = ".prev"

// setAsideAccountToken moves the account's token aside so the login after it
// signs in afresh, and returns what to do once the login has ended: drop the
// old token if a new one was written, put it back otherwise.
//
// Login used to delete the token first. Abandoning the sign-in -- Esc,
// Ctrl-C, closing the window, or a stray "l" in the TUI's account list --
// then left a working account with no credentials at all. A process killed
// mid-login cannot run the returned function; restoreSetAsideTokens, which
// every command runs at start, puts the token back then.
func setAsideAccountToken(session *Session, configPath string, acc *cfg_acc.AccountConfig) func() {
	tokenPath, err := session.accounts().TokenPath(filepath.Dir(configPath), *acc)
	if err != nil || tokenPath == "" {
		return func() {}
	}
	prev := tokenPath + setAsideSuffix
	if err := os.Rename(tokenPath, prev); err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(session.errOut(), "%s Could not set the old token aside: %v\n", app.PrefixWarn, err)
		}
		return func() {}
	}
	return func() { settleSetAsideToken(tokenPath) }
}

// settleSetAsideToken resolves a set-aside token: a new token at tokenPath
// wins and the old one goes; with none, the old one comes back.
func settleSetAsideToken(tokenPath string) {
	prev := tokenPath + setAsideSuffix
	if _, err := os.Stat(prev); err != nil {
		return
	}
	if _, err := os.Stat(tokenPath); err == nil {
		_ = os.Remove(prev)
		return
	}
	_ = os.Rename(prev, tokenPath)
}

// restoreSetAsideTokens settles any token a killed login left aside.
func restoreSetAsideTokens(session *Session) {
	if session.Config == nil || session.Config.ConfigDir == "" || session.Config.DryRun {
		return
	}
	dir, configPath, _ := cfg_g.ResolveConfigPath(session.Config)
	release, err := dirlock.GuardFile(configPath)
	defer release()
	if err != nil {
		fmt.Fprintf(session.errOut(), "%s Token recovery: %v\n", app.PrefixWarn, err)
		return
	}
	if pending, err := cfg_g.PendingRename(dir); err != nil || pending != nil {
		return
	}
	if err := checkTokenOwners(session.accounts(), dir, session.Config.Accounts); err != nil {
		fmt.Fprintf(session.errOut(), "%s Token recovery: %v\n", app.PrefixWarn, err)
		return
	}
	for _, acc := range session.Config.Accounts {
		tokenPath, err := session.accounts().TokenPath(dir, acc)
		if err != nil || tokenPath == "" {
			continue
		}
		settleSetAsideToken(tokenPath)
		if !session.Config.ReadOnly {
			if err := restoreLegacyToken(tokenPath, tokenFiles(session, dir, acc)); err != nil {
				fmt.Fprintf(session.errOut(), "%s Token recovery for %q: %v\n", app.PrefixWarn, acc.Name, err)
			}
		}
	}
}

// Include backups and older file names before acting on any one token.
func checkTokenOwners(ops AccountOps, dir string, accounts []cfg_acc.AccountConfig) error {
	if err := cfg_g.CheckAccountPaths(accounts); err != nil {
		return err
	}
	owners := make(map[string]string)
	for _, acc := range accounts {
		for _, path := range ops.TokenFiles(dir, acc) {
			if owner, exists := owners[path]; exists && owner != acc.Name {
				return fmt.Errorf("accounts %q and %q share token path %s", owner, acc.Name, path)
			}
			owners[path] = acc.Name
		}
	}
	return nil
}

func restoreLegacyToken(current string, paths []string) error {
	// A sign-in can have placed the current token aside deliberately.
	if hasAny([]string{current, current + setAsideSuffix}) {
		return nil
	}
	var source string
	for _, path := range paths {
		if path == current || !hasAny([]string{path, path + setAsideSuffix}) {
			continue
		}
		if source != "" && source != path {
			return fmt.Errorf("multiple legacy credentials remain; check %s and %s", source, path)
		}
		source = path
	}
	if source == "" {
		return nil
	}
	settleSetAsideToken(source)
	return os.Rename(source, current)
}
