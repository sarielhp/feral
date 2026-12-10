package gmail

import (
	"encoding/base64"
	"fmt"
	"log/slog"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
	"strings"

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
	labelsRes, err := srv.Users.Labels.List("me").Do()
	if err != nil {
		return "", fmt.Errorf("failed to list Gmail labels: %w", err)
	}
	for _, l := range labelsRes.Labels {
		if strings.EqualFold(l.Name, targetLabel) {
			destLabelID = l.Id
			break
		}
	}

	if destLabelID == "" {
		return "", fmt.Errorf("target label %q not found on Gmail server", targetLabel)
	}

	msg := &gmailapi.Message{
		Raw:      base64.URLEncoding.EncodeToString(rawBytes),
		LabelIds: []string{destLabelID},
	}

	inserted, err := srv.Users.Messages.Insert("me", msg).Do()
	if err != nil {
		return "", err
	}
	// The message is uploaded: a failure to undo a filter must not fail the
	// upload, or a mover would upload it a second time.
	if undoErr := undoFilterSorting(srv, inserted.Id, inserted.LabelIds, destLabelID); undoErr != nil {
		c.rep.Warnf("Uploaded to %s, but could not undo a Gmail filter that re-filed it: %v", targetLabel, undoErr)
	}
	return email.ID(inserted.Id), nil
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
		have = got.LabelIds
	}
	add, remove := filterCorrection(have, destLabelID)
	if len(add) == 0 && len(remove) == 0 {
		return nil
	}
	slog.Debug("gmail upload: undoing filter", slog.String("id", id), slog.Any("labels", have),
		slog.Any("add", add), slog.Any("remove", remove))
	_, err := srv.Users.Messages.Modify("me", id, &gmailapi.ModifyMessageRequest{AddLabelIds: add, RemoveLabelIds: remove}).Do()
	return err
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
