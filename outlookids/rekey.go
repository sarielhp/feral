package outlookids

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/fileformat"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/watcher"
)

// The staged cache carries its own recovery record across both renames.
const rekeyFile = "immutable_rekey.json"

type rekeyRecord struct {
	Format   int                   `json:"format"`
	Account  string                `json:"account"`
	Original []email.ID            `json:"original"`
	Rename   map[email.ID]email.ID `json:"rename"`
}

func saveRekey(staging, account string, rename map[email.ID]email.ID, ids []email.ID) error {
	for _, target := range rename {
		if next, found := rename[target]; found && next != target {
			return errors.New("overlapping Outlook ID schemes prevent safe replay")
		}
	}
	data, err := json.Marshal(rekeyRecord{Format: fileformat.Current, Account: account, Rename: rename, Original: ids})
	if err != nil {
		return err
	}
	return dirlock.AtomicWrite(filepath.Join(staging, rekeyFile), data, 0600)
}

func finishRekey(opts Options) error {
	path := filepath.Join(opts.Account.Path(), rekeyFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var record rekeyRecord
	if json.Unmarshal(data, &record) != nil || record.Rename == nil || record.Account != opts.AccountName {
		return fmt.Errorf("cannot recover Outlook ID translation from %s", path)
	}
	if checkErr := fileformat.Check(path, record.Format); checkErr != nil {
		return checkErr
	}
	// The watcher or reminders may already have been written before a crash.
	for _, id := range record.Rename {
		record.Rename[id] = id
	}
	// IDs recorded after the swap already belong to the new scheme.
	original := make(map[email.ID]bool, len(record.Original))
	for _, id := range record.Original {
		original[id] = true
	}
	seen, err := watcher.SeenIDs(opts.CacheRoot, opts.AccountName)
	if err != nil {
		return err
	}
	for _, id := range seen {
		if !original[id] {
			record.Rename[id] = id
		}
	}
	if err := watcher.RekeySeen(opts.CacheRoot, opts.AccountName, record.Rename); err != nil {
		return fmt.Errorf("renaming watcher IDs: %w", err)
	}
	if err := followup.Rekey(opts.CacheRoot, opts.AccountName, func(id email.ID) (email.ID, bool) {
		newID, mapped := record.Rename[id]
		if !mapped && !original[id] {
			return id, true
		}
		return newID, mapped
	}); err != nil {
		return fmt.Errorf("renaming follow-up reminders: %w", err)
	}
	return os.Remove(path)
}
