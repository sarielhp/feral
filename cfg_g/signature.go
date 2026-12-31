package cfg_g

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sarielhp/feral/cache/dirlock"
)

// SignatureFile is the name of an account's signature inside its directory
// (AccountDir). It is plain text, and so carries no format field: the
// configuration directory's manifest (config_meta.json) covers it. Because it
// lives in the account's directory, `account rename` moves it with the rest.
const SignatureFile = "signature.txt"

// SignaturePath is where the account named name keeps its signature, or ""
// when there is no configuration directory to look in. It never falls back
// to the user's home: a config built without one -- every test that builds a
// Config by hand -- must not read the real configuration.
func SignaturePath(configDir, name string) string {
	if configDir == "" || name == "" {
		return ""
	}
	return filepath.Join(AccountDir(configDir, name), SignatureFile)
}

// ReadSignature is the account's stored signature as written, and whether it
// has a signature file at all; an empty file is a signature set to nothing.
// A missing file is not an error.
func ReadSignature(configDir, name string) (string, bool, error) {
	path := SignaturePath(configDir, name)
	if path == "" {
		return "", false, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading the signature of account %q: %w", name, err)
	}
	return string(data), true, nil
}

// WriteSignature stores sig as the account's signature, replacing the file
// atomically and creating the account's directory if it is missing. The
// caller normalizes sig; an empty one is stored as an empty file. Under
// --dry-run it writes nothing and returns ErrConfigWriteForbidden, as
// SaveConfigFile does.
func WriteSignature(configDir, name, sig string) error {
	if configWritesForbidden.Load() {
		return ErrConfigWriteForbidden
	}
	path := SignaturePath(configDir, name)
	if path == "" {
		return fmt.Errorf("account %q has no configuration directory to keep a signature in", name)
	}
	configPath := filepath.Join(configDir, SharedFiles[0])
	release, err := dirlock.GuardFile(configPath)
	defer release()
	if err != nil {
		return err
	}
	if err := checkNoPendingRename(configDir); err != nil {
		return err
	}
	if _, err := os.Stat(configPath); !errors.Is(err, fs.ErrNotExist) {
		fc, loadErr := LoadConfigFile(configPath)
		if loadErr != nil {
			return loadErr
		}
		if _, err := NamedAccount(*fc.Accounts, name); err != nil {
			return err
		}
	}
	if err := writeSignatureFile(path, sig); err != nil {
		return fmt.Errorf("the signature of account %q: %w", name, err)
	}
	return nil
}

// writeSignatureFile writes a signature file: WriteSignature's, and the
// sync's, which names the file by its account's directory.
func writeSignatureFile(path, sig string) error {
	if configWritesForbidden.Load() {
		return ErrConfigWriteForbidden
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return atomicWriteFile(path, []byte(sig), 0600)
}

// removeSignatureFile removes a signature file: a signature deleted on
// another machine, which leaves this one with none (not an empty one).
func removeSignatureFile(path string) error {
	if configWritesForbidden.Load() {
		return ErrConfigWriteForbidden
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// EditorCommand is the program and arguments that edit path; see
// EditorWords for which.
func EditorCommand(cfg *Config, path string) (string, []string) {
	words := EditorWords(cfg)
	return words[0], append(words[1:], path)
}

// DefaultEditor is the editor a first run writes into config.json, program
// first. It is a setting, not a rule: what runs is the configured editor
// with exactly its editor_args, and nothing adds a flag to a program by name.
func DefaultEditor() []string { return []string{"emacs", "-nw"} }

// EditorWords is the editor EditorCommand runs, program first, without the
// file -- what `config get editor` prints: the configured editor with
// exactly its editor_args, else $EDITOR split into words, else
// DefaultEditor. A nil config is the environment's choice alone.
func EditorWords(cfg *Config) []string {
	if cfg != nil && cfg.Editor != "" {
		return append([]string{cfg.Editor}, cfg.EditorArgs...)
	}
	if env := os.Getenv("EDITOR"); env != "" {
		if words, err := SplitCommandLine(env); err == nil && len(words) > 0 {
			return words
		}
		return []string{env}
	}
	return DefaultEditor()
}
