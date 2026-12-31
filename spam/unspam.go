package spam

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
	"github.com/sarielhp/feral/train"
	"mime"
	"net/mail"
	"os"
)

// wasSpamTrained reports whether either spam training ledger records msgID.
// A damaged ledger is treated as not recording it: the unspam itself is the
// user's decision and must still go through.
func wasSpamTrained(configDir string, downloadDir cachedir.Account, msgID email.ID) bool {
	if train.OpenOrEmpty(train.MessageIDPath(configDir)).Has(string(msgID)) {
		return true
	}
	return train.OpenOrEmpty(train.SpamUIDPath(downloadDir)).Has(string(msgID))
}

// trainHamOnce trains emailBytes as ham once. When the message was recorded
// as spam-trained it unregisters that spam training in the same bogofilter
// call (-Sn); otherwise it only registers ham (-n). Training is best-effort:
// the user's unspam decision always stands.
func trainHamOnce(rep report.Reporter, emailBytes []byte, msgID email.ID, config *cfg_g.Config, spamTrained bool) {
	if cfg_g.LocalWritesForbidden() {
		rep.Warnf("Bogofilter ham training skipped for %s: %v\n", msgID, cfg_g.ErrLocalWriteForbidden)
		return
	}
	flag := "-n"
	if spamTrained {
		flag = "-Sn"
	}
	if err := trainBogofilter(emailBytes, flag, "ham"); err != nil {
		rep.Warnf("Bogofilter ham training failed for %s: %v\n", msgID, err)
		return
	}
	if !config.Quiet {
		rep.Successf("Learned message %s as ham locally.\n", msgID)
	}
}

// clearTrainedDBs forgets a message across all three training records, so the
// filter can be retrained on it from scratch.
//
// There used to be two removal routines here, one for the files holding a JSON
// list and one for the file holding a JSON map. A Ledger reads either shape, so
// there is one path now.
func clearTrainedDBs(rep report.Reporter, downloadDir cachedir.Account, configDir string, msgID email.ID, quiet bool) {
	paths := []string{
		train.MessageIDPath(configDir),
		train.SpamUIDPath(downloadDir),
		train.HamPath(downloadDir),
	}
	for _, path := range paths {
		removed, err := train.OpenOrEmpty(path).Remove(string(msgID))
		if err != nil {
			if !quiet {
				rep.Warnf("    could not update %s: %v\n", path, err)
			}
			continue
		}
		if removed && !quiet {
			rep.Printf("%v\n", path)
		}
	}
}

// UnspamByID trains the message named by targetID as ham, records the user's
// ham override, and moves it back to the inbox. Under ReadOnly it stops after
// the local training and reports the move it would have made.
func UnspamByID(rep report.Reporter, client interface {
	Validate() error
	mailclient.ConfigProvider
	mailclient.EmailWriter
	mailclient.LabelReader
}, config *cfg_g.Config, targetID string) error {
	if err := client.Validate(); err != nil {
		return err
	}

	msgID, folderName, err := cache.FindCachedEmailByID(client.Config().AccountCache, targetID)
	if err != nil {
		return err
	}

	emailBytes, err := msg.Read(client.Config().AccountCache, msgID)
	if err != nil {
		return fmt.Errorf("failed to read cached email %s: %w", msgID, err)
	}

	subject := ""
	if m, errParse := mail.ReadMessage(bytes.NewReader(emailBytes)); errParse == nil {
		dec := new(mime.WordDecoder)
		subject = email.DecodeHeader(dec, m.Header.Get("Subject"))
	}
	if subject == "" {
		subject = "(No Subject)"
	}

	if !config.Quiet {
		rep.Infof("Training message %s (%q) as ham locally...\n", targetID, subject)
	}

	spamTrained := wasSpamTrained(config.ConfigDir, client.Config().AccountCache, msgID)
	trainHamOnce(rep, emailBytes, msgID, config, spamTrained)
	clearTrainedDBs(rep, client.Config().AccountCache, config.ConfigDir, msgID, config.Quiet)

	_ = msg.SetOverride(client.Config().AccountCache, msgID, msg.OverrideHam)

	if config.ReadOnly || mailclient.ClientRefuses(client) {
		rep.Printf("[DRY-RUN] Would move message %s to %s\n", targetID, client.InboxFolder())
		return nil
	}

	if !config.Quiet {
		rep.Successf("Successfully learned message %s as ham locally.\n", targetID)
		rep.Infof("Moving message back to inbox on server...\n")
	}
	folderName = folderindex.SourceName(client, folderName)
	if err := client.MoveToInbox([]email.ID{msgID}, label.FromServer(folderName)); err != nil {
		return fmt.Errorf("failed to move message to inbox: %w", err)
	}

	if !config.Quiet {
		rep.Successf("Successfully moved message %s to inbox.\n", targetID)
	}

	return nil
}

// UnspamFolder trains every message in folder as ham, records each as a ham
// override, and moves them back to the inbox. Under ReadOnly it trains locally
// and reports the move it would make; an empty folder succeeds having done
// nothing.
func UnspamFolder(rep report.Reporter, client interface {
	Validate() error
	mailclient.ConfigProvider
	mailclient.EmailFetcher
	mailclient.EmailWriter
	mailclient.LabelReader
}, config *cfg_g.Config, folder label.Folder) error {
	if err := client.Validate(); err != nil {
		return err
	}
	folderName := folder.String()

	rep.Infof("Running in Folder Unspam Mode, targeting folder '%s'...\n", folderName)

	cacheSubdir := cfg_g.SanitizeLabelForCache(folderName)
	ids, err := client.FetchAndDownloadEmails(folder, cacheSubdir)
	if err != nil {
		return err
	}

	if len(ids) == 0 {
		rep.Infof("Folder %q is empty or no emails found. Nothing to unspam.\n", folderName)
		return nil
	}

	rep.Infof("Training Bogofilter on %d ham emails from folder %q...\n", len(ids), folderName)

	successIDs := []email.ID{}
	for _, id := range ids {
		exists, _ := msg.Exists(client.Config().AccountCache, id)
		if !exists {
			continue
		}

		emailBytes, err := msg.Read(client.Config().AccountCache, id)
		if err != nil {
			rep.Warnf("Error reading cached email ID %s: %v\n", id, err)
			continue
		}

		spamTrained := wasSpamTrained(config.ConfigDir, client.Config().AccountCache, id)
		trainHamOnce(rep, emailBytes, id, config, spamTrained)
		clearTrainedDBs(rep, client.Config().AccountCache, config.ConfigDir, id, config.Quiet)
		_ = msg.SetOverride(client.Config().AccountCache, id, msg.OverrideHam)
		successIDs = append(successIDs, id)
	}

	if len(successIDs) > 0 {
		rep.Successf("Successfully trained Bogofilter on %d email(s) as ham.\n", len(successIDs))
		if config.ReadOnly || mailclient.ClientRefuses(client) {
			rep.Printf("[DRY-RUN] Would move %d message(s) to %s\n", len(successIDs), client.InboxFolder())
			return nil
		}
		rep.Infof("Moving %d email(s) back to inbox on server...\n", len(successIDs))
		if err := client.MoveToInbox(successIDs, folder); err != nil {
			return fmt.Errorf("failed to move messages to inbox: %w", err)
		}

		rep.Successf("Successfully moved %d email(s) to inbox.\n", len(successIDs))
	} else {
		rep.Warnf("No emails successfully trained as ham.\n")
	}

	return nil
}

// ResetLearning drops every message's scan evidence and the account's training
// records, leaving the user's overrides intact. It is the "start over"
// path for a filter whose scores have been poisoned.
func ResetLearning(rep report.Reporter, config *cfg_g.Config) error {
	downloadDir := config.AccountCache
	configDir := config.ConfigDir

	if !config.Quiet {
		rep.Infof("Resetting all spam scores and classifications in cache for account...\n")
	}

	if err := msg.ForgetAllEvidence(downloadDir); err != nil {
		return fmt.Errorf("failed to reset classifications: %w", err)
	}

	if err := forgetTrained(downloadDir, configDir); err != nil {
		return err
	}
	for _, path := range []string{
		train.SpamUIDPath(downloadDir),
		train.HamPath(downloadDir),
	} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			if !config.Quiet {
				rep.Warnf("    Warning: failed to remove %s: %v\n", path, err)
			}
		}
	}

	if !config.Quiet {
		rep.Successf("Successfully reset all cache scores and local training data.\n")
	}

	return nil
}

// forgetTrained takes the account's messages off the ledger every account
// shares. Deleting the ledger, as a reset used to, made the other accounts
// teach the filter all their spam a second time.
func forgetTrained(account cachedir.Account, configDir string) error {
	var ids []string
	msg.ForEachID(account, func(id email.ID) bool {
		ids = append(ids, string(id))
		return false
	})
	ids = append(ids, train.OpenOrEmpty(train.SpamUIDPath(account)).IDs()...)
	// A message marked as spam leaves the cache but stays listed in the spam
	// folder, which is where learning again would look for it.
	folders, err := folderindex.Folders(account)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("listing the account's folders: %w", err)
	}
	for _, folder := range folders {
		listed, listErr := folderindex.IDs(account, folder)
		if listErr != nil && !errors.Is(listErr, os.ErrNotExist) {
			return fmt.Errorf("listing %s: %w", folder, listErr)
		}
		for _, id := range listed {
			ids = append(ids, string(id))
		}
	}
	ledger, err := train.Open(train.MessageIDPath(configDir))
	if err != nil {
		return err
	}
	if _, err := ledger.RemoveAll(ids); err != nil {
		return fmt.Errorf("forgetting the account's trained messages: %w", err)
	}
	return nil
}
