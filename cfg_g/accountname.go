package cfg_g

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
)

// An account's name is its identity on disk as well as on the command line:
// it names the account's directory under accounts/, its cache directory, its
// OAuth token file and its watcher state. So a new name is held to rules an
// old one never was.
//
//   - Letters, digits, '-' and '_', starting with a letter. Those are the
//     characters the file-name sanitizers keep as they are, so two names
//     never share a directory, and `%name:label` always parses.
//   - Not a reserved word. "default" is what the program used to call an
//     account it made up, and what an account cache with no name falls back
//     to (cachedir.ForAccount), so an account named "default" shares that
//     directory; it also reads as "whichever account is the default", which
//     `account default` now names. "all" is how -A asks for every account.
//
// An existing account that breaks the rules still loads -- refusing it would
// lock its owner out of the command that renames it -- and `account list` and
// `config check` say what to do about it.

// ReservedAccountNames are the names no account may take.
var ReservedAccountNames = []string{"default", "all"}

var accountNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)

// maxAccountName bounds a name, which becomes a file name several times over.
const maxAccountName = 64

// ValidateAccountName reports why name cannot be an account's name, or nil.
func ValidateAccountName(name string) error {
	return validateName("account", name, maxAccountName, "its provider or what it is for")
}

// validateName holds an account or machine name to the shared rule.
func validateName(kind, name string, maxLen int, example string) error {
	switch {
	case name == "":
		return fmt.Errorf("a %s name cannot be empty", kind)
	case isReservedSelector(name) || (kind == "account" && cachedir.Reserved(name)):
		return fmt.Errorf("%q is reserved and cannot name a %s; choose a name for the %s itself, such as %s", name, kind, kind, example)
	case len(name) > maxLen:
		return fmt.Errorf("%s name %q is longer than %d characters", kind, name, maxLen)
	case !accountNamePattern.MatchString(name):
		return fmt.Errorf("%s name %q may hold only letters, digits, '-' and '_', and must start with a letter", kind, name)
	}
	return nil
}

// IsReservedAccountName checks selectors and shared cache directory names.
func IsReservedAccountName(name string) bool {
	return isReservedSelector(name) || cachedir.Reserved(name)
}

func isReservedSelector(name string) bool {
	for _, r := range ReservedAccountNames {
		if strings.EqualFold(name, r) {
			return true
		}
	}
	return false
}

// accountKey is the one comparison key for an account's name: the fold
// Lookup matches by, lower-cased. Every account-name comparison in the
// sync and merge code goes through it, so "Work" and "work" -- a case-only
// rename of the same account -- are the one account there as everywhere
// else. The spelling written out is this machine's; the key only decides
// what matches what.
func accountKey(name string) string { return strings.ToLower(name) }

// hasAccountName reports whether names holds name, matched by accountKey.
func hasAccountName(names []string, name string) bool {
	key := accountKey(name)
	for _, n := range names {
		if accountKey(n) == key {
			return true
		}
	}
	return false
}

// CheckNewAccountName validates name and checks that it identifies no other
// account: not its name, display name or alias, since Lookup accepts all
// three. self is the index of the account being renamed, or -1 for a new one.
func CheckNewAccountName(accounts []cfg_acc.AccountConfig, name string, self int) error {
	if err := ValidateAccountName(name); err != nil {
		return err
	}
	for i, acc := range accounts {
		if i == self {
			continue
		}
		if LegacySanitizeLabelForCache(acc.Name) == accountKey(name) || strings.EqualFold(acc.DisplayName, name) || matchesAlias(acc, name) {
			return fmt.Errorf("account %q already exists (it names account %q)", name, acc.Name)
		}
	}
	return nil
}

// CheckAccountPaths establishes ownership of both generations of file
// names before resolving any settings, caches, or OAuth token backups.
func CheckAccountPaths(accounts []cfg_acc.AccountConfig) error {
	owners := map[string]string{}
	for _, acc := range accounts {
		current := SanitizeLabelForCache(acc.Name)
		legacy := LegacySanitizeLabelForCache(acc.Name)
		for _, key := range []string{current, legacy} {
			if owner, ok := owners[key]; ok {
				return fmt.Errorf("accounts %q and %q share the path %q; separate their settings and credentials before continuing", owner, acc.Name, key)
			}
		}
		owners[current], owners[legacy] = acc.Name, acc.Name
	}
	return nil
}

// AccountDir is the directory holding an account's own files -- account.json,
// its white and black lists, its rules and its signature -- under the
// configuration directory.
func AccountDir(configDir, name string) string {
	return filepath.Join(configDir, "accounts", SanitizeLabelForCache(name))
}

// AccountFiles are the paths under configDir named after an account: its
// directory, and the list and rules files that predate it. Renaming an account
// moves each of them.
func AccountFiles(configDir, name string) []string {
	safe := SanitizeLabelForCache(name)
	return []string{
		AccountDir(configDir, name),
		filepath.Join(configDir, safe+"_whitelist.json"),
		filepath.Join(configDir, safe+"_blacklist.json"),
		filepath.Join(configDir, safe+"_rules.json"),
	}
}

// markDefault sets IsDefault on the account name names, and clears it on the
// rest. A name that matches no account marks none, and DefaultOf falls back to
// the first: `account list` and `config check` report the dangling name.
func markDefault(accounts []cfg_acc.AccountConfig, name string) {
	for i := range accounts {
		accounts[i].IsDefault = name != "" && strings.EqualFold(accounts[i].Name, name)
	}
}

// DefaultOf is the account a command that names none acts on: the one marked
// default, or else the first. Nil when there are no accounts.
func DefaultOf(accounts []cfg_acc.AccountConfig) *cfg_acc.AccountConfig {
	if len(accounts) == 0 {
		return nil
	}
	for i := range accounts {
		if accounts[i].IsDefault {
			return &accounts[i]
		}
	}
	return &accounts[0]
}

// DanglingDefault reports a default_account that names no account.
func DanglingDefault(accounts []cfg_acc.AccountConfig, name string) bool {
	if name == "" {
		return false
	}
	for _, acc := range accounts {
		if strings.EqualFold(acc.Name, name) {
			return false
		}
	}
	return true
}
