package cfg_g

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sarielhp/feral/fileformat"
)

// ApprovedSendersFile is the name, inside an account's settings directory,
// of the list of senders approved in the new-sender screener. It is a
// shared file (see SharedFiles): cfg_g loads and saves it through
// SaveConfigFile, and config sync exports it with the account's other
// files. The screener package reads it through LoadApprovedSenders and
// writes nothing itself.
const ApprovedSendersFile = "approved_senders.json"

// approvedSendersDocument is approved_senders.json as written: an object
// carrying its format, like account.json. The list itself is a set (the
// syncfields table's syncSet entry for approved_senders), so it is kept
// sorted and merged element by element.
type approvedSendersDocument struct {
	Format          int      `json:"format"`
	ApprovedSenders []string `json:"approved_senders"`
}

// ApprovedSendersPath is where the named account keeps its approved
// senders, or "" when there is no configuration directory to look in or no
// account named. It never falls back to the user's home.
func ApprovedSendersPath(configDir, name string) string {
	if configDir == "" || name == "" {
		return ""
	}
	return filepath.Join(AccountDir(configDir, name), ApprovedSendersFile)
}

// LoadApprovedSenders reads the approved senders at path. A missing file
// is an empty list; one that cannot be read, does not parse or was written
// in a newer format is an error, never an empty list -- exactly as the
// loader treats the white and black lists, so a damaged list stops the
// config load instead of being saved back as empty.
func LoadApprovedSenders(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return parseApprovedSenders(path, data)
}

func parseApprovedSenders(path string, data []byte) ([]string, error) {
	var doc approvedSendersDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, damagedFile(path, err)
	}
	if err := fileformat.Check(path, doc.Format); err != nil {
		return nil, err
	}
	return nonNil(doc.ApprovedSenders), nil
}

// loadApprovedSendersFile is LoadApprovedSenders for the config load: it
// names the file it returned in reads, so a later save can tell whether
// another process changed it in between.
func loadApprovedSendersFile(path string, reads diskReads) ([]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		reads.record(path, nil)
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	reads.record(path, data)
	return parseApprovedSenders(path, data)
}

// approvedSendersValue is list as the file holds it.
func approvedSendersValue(list []string) approvedSendersDocument {
	return approvedSendersDocument{Format: fileformat.Current, ApprovedSenders: nonNil(list)}
}
