package gmail

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/sarielhp/feral/cache/dirlock"

	"strings"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"

	gmailapi "google.golang.org/api/gmail/v1"
)

func ensureFolderGmail(rep report.Reporter, config *Config, folderName string) error {
	srv, err := GetGmailService(rep, config)
	if err != nil {
		return err
	}
	labelsRes, err := srv.Users.Labels.List("me").Do()
	if err != nil {
		return fmt.Errorf("failed to list Gmail labels: %w", err)
	}
	labelNameToID := make(map[string]string, len(labelsRes.Labels))
	labelIDToName := make(map[string]string, len(labelsRes.Labels))
	for _, l := range labelsRes.Labels {
		labelNameToID[strings.ToLower(l.Name)] = l.Id
		labelIDToName[l.Id] = l.Name
	}
	_, err = ensureLabelHierarchyREST(rep, srv, folderName, labelNameToID, labelIDToName)
	return err
}

func (c *client) EnsureLabelExists(folder label.Folder) error {
	name := folder.String()
	return ensureFolderGmail(c.rep, c.config, name)
}

func (c *client) UploadRawEmail(rawBytes []byte, target label.Folder) (email.ID, error) {
	targetLabel := target.String()
	srv, err := GetGmailService(c.rep, c.config)
	if err != nil {
		return "", err
	}

	// Ensure the label exists
	if ensureErr := c.EnsureLabelExists(target); ensureErr != nil {
		return "", ensureErr
	}

	// Resolve target label ID
	destLabelID := ""
	if id, ok := systemLabelID(targetLabel); ok {
		destLabelID = id
	} else {
		labelsRes, listErr := srv.Users.Labels.List("me").Do()
		if listErr != nil {
			return "", fmt.Errorf("failed to list Gmail labels: %w", listErr)
		}
		for _, l := range labelsRes.Labels {
			if strings.EqualFold(l.Name, targetLabel) {
				destLabelID = l.Id
				break
			}
		}
	}

	if destLabelID == "" {
		return "", fmt.Errorf("target label %q not found on Gmail server", targetLabel)
	}

	return c.insertAndFile(srv, rawBytes, destLabelID)
}

// A filter can undo an insert. Retain that object's ID until its labels
// confirm filing, so a later retry repairs the same object.
func (c *client) insertAndFile(srv *gmailapi.Service, raw []byte, dest string) (email.ID, error) {
	var marker string
	if !c.config.AccountCache.IsZero() {
		dir := filepath.Join(c.config.AccountCache.Path(), "gmail_filing")
		digest := fmt.Sprintf("%x-%x", sha256.Sum256(raw), sha256.Sum256([]byte(dest)))
		marker = filepath.Join(dir, digest)
		release, err := dirlock.GuardFile(filepath.Join(dir, digest[:2]))
		defer release()
		if err != nil {
			return "", err
		}
		saved, err := os.ReadFile(marker)
		if err == nil {
			if len(saved) == 0 {
				return "", fmt.Errorf("empty pending Gmail upload record %s", marker)
			}
			return finishFiling(srv, &gmailapi.Message{Id: string(saved)}, dest, marker)
		}
		if !os.IsNotExist(err) {
			return "", err
		}
	}
	msg := &gmailapi.Message{Raw: base64.URLEncoding.EncodeToString(raw), LabelIds: []string{dest}}
	inserted, err := srv.Users.Messages.Insert("me", msg).Do()
	if err != nil {
		return "", err
	}
	if inserted.Id == "" {
		return "", fmt.Errorf("the Gmail API did not identify the inserted message")
	}
	if marker != "" {
		if err := dirlock.AtomicWrite(marker, []byte(inserted.Id), 0600); err != nil {
			return email.ID(inserted.Id), fmt.Errorf("message inserted on Gmail with ID %s, could not record pending filing: %w", inserted.Id, err)
		}
	}
	return finishFiling(srv, inserted, dest, marker)
}

func finishFiling(srv *gmailapi.Service, inserted *gmailapi.Message, dest, marker string) (email.ID, error) {
	id := email.ID(inserted.Id)
	if err := undoFilterSorting(srv, inserted.Id, inserted.LabelIds, dest); err != nil {
		return id, fmt.Errorf("message inserted on Gmail with ID %s, filing in %s remains unconfirmed: %w", id, dest, err)
	}
	if marker != "" {
		if err := os.Remove(marker); err != nil {
			return id, fmt.Errorf("cannot retire pending filing of %s: %w", id, err)
		}
	}
	return id, nil
}

// undoFilterSorting puts an inserted message back where it was uploaded to.
// A Gmail filter acts on a message inserted through the API -- although
// Google documents insert as bypassing most classification -- and it has
// acted by the time insert returns: checked live on 2026-11-24
// (integration/gmail_filter_live_test.go), where the insert response
// already carried the filter's label. A filter can archive (take INBOX
// off), label, trash or mark spam; whatever of that have, the labels the
// insert response reports, shows is reversed. Should a response carry no
// labels, they are read back instead.
func undoFilterSorting(srv *gmailapi.Service, id string, have []string, destLabelID string) error {
	if len(have) == 0 {
		got, err := srv.Users.Messages.Get("me", id).Format("minimal").Do()
		if err != nil {
			return fmt.Errorf("read labels back: %w", err)
		}
		if got.Id != id {
			return fmt.Errorf("unexpected Gmail message ID while verifying labels for %s", id)
		}
		have = got.LabelIds
	}
	add, remove := filterCorrection(have, destLabelID)
	if len(add) == 0 && len(remove) == 0 {
		return nil
	}
	slog.Debug("gmail upload: undoing filter", slog.String("id", id), slog.Any("labels", have),
		slog.Any("add", add), slog.Any("remove", remove))
	updated, err := srv.Users.Messages.Modify("me", id, &gmailapi.ModifyMessageRequest{AddLabelIds: add, RemoveLabelIds: remove}).Do()
	if err != nil {
		return err
	}
	if add, remove := filterCorrection(updated.LabelIds, destLabelID); len(add)+len(remove) != 0 || updated.Id != id {
		return fmt.Errorf("the Gmail API did not confirm the requested labels for %s", id)
	}
	return nil
}

// filterCorrection is what to add to and remove from a message carrying have
// so that it is in destLabelID and in nothing a filter filed it under: no
// other user label, not the trash, not spam. The rest (read, starred,
// important, a category) says nothing about where the message is, and is
// left alone.
func filterCorrection(have []string, destLabelID string) (add, remove []string) {
	found := false
	for _, l := range have {
		switch {
		case l == destLabelID:
			found = true
		case strings.HasPrefix(l, "Label_"), l == "TRASH", l == "SPAM":
			remove = append(remove, l)
		}
	}
	if !found {
		add = []string{destLabelID}
	}
	return add, remove
}
