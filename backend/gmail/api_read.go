package gmail

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"

	gmailapi "google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
)

const gmailBatchLimit = 1000

// inBatches calls change with ids, at most gmailBatchLimit at a time. When a
// later batch fails, the earlier ones have been applied: the error names the
// messages that were not, so the caller records those that were. It used to
// be the bare error, which every caller reads as "nothing changed".
func inBatches(ids []string, change func(batch []string) error) error {
	for i := 0; i < len(ids); i += gmailBatchLimit {
		err := change(ids[i:min(i+gmailBatchLimit, len(ids))])
		if err != nil && i > 0 {
			return &mailclient.PartialMoveError{Failed: email.IDs(ids[i:]), Err: err, What: "changed"}
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func batchModifyChunked(srv *gmailapi.Service, ids []string, addLabels, removeLabels []string) error {
	return inBatches(ids, func(batch []string) error {
		req := &gmailapi.BatchModifyMessagesRequest{Ids: batch, AddLabelIds: addLabels, RemoveLabelIds: removeLabels}
		return srv.Users.Messages.BatchModify("me", req).Do()
	})
}

// modifyMessages changes the labels of ids. A single message goes through
// messages.modify, which answers 404 for a message that no longer exists:
// batchModify answers success for one (checked live on 2026-11-24), so a
// move of a deleted message used to report that it had moved -- and waking
// a snoozed message deleted on the server dropped its record silently. A
// batch keeps batchModify, which cannot say which of its messages were
// missing.
func modifyMessages(srv *gmailapi.Service, ids []string, addLabels, removeLabels []string) error {
	if len(ids) != 1 {
		return batchModifyChunked(srv, ids, addLabels, removeLabels)
	}
	req := &gmailapi.ModifyMessageRequest{AddLabelIds: addLabels, RemoveLabelIds: removeLabels}
	_, err := srv.Users.Messages.Modify("me", ids[0], req).Do()
	var gErr *googleapi.Error
	if errors.As(err, &gErr) && gErr.Code == http.StatusNotFound {
		return fmt.Errorf("message %s: %w", ids[0], mailclient.ErrMessageGone)
	}
	return err
}

func batchDeleteChunked(srv *gmailapi.Service, ids []string) error {
	return inBatches(ids, func(batch []string) error {
		return srv.Users.Messages.BatchDelete("me", &gmailapi.BatchDeleteMessagesRequest{Ids: batch}).Do()
	})
}

// setReadGmailREST adds or removes Gmail's UNREAD label. BatchModify accepts at
// most 1000 ids per call, so a whole folder marked read in one keystroke goes
// out as as many calls as it needs.
func setReadGmailREST(rep report.Reporter, config *Config, messageIDs []email.ID, read bool) error {
	if len(messageIDs) == 0 {
		return nil
	}
	srv, err := GetGmailService(rep, config)
	if err != nil {
		return err
	}
	var add, remove []string
	if read {
		remove = []string{"UNREAD"}
	} else {
		add = []string{"UNREAD"}
	}
	return batchModifyChunked(srv, email.IDStrings(messageIDs), add, remove)
}

// setFlaggedGmail adds or removes Gmail's STARRED label, the flag. It
// rides the same batchModify as the read flag above, chunked at the
// same limit. batchModify cannot say which of a batch's messages it
// refused, so a failed batch counts as refused whole (inBatches).
func setFlaggedGmail(srv *gmailapi.Service, messageIDs []email.ID, flagged bool) error {
	var add, remove []string
	if flagged {
		add = []string{"STARRED"}
	} else {
		remove = []string{"STARRED"}
	}
	return batchModifyChunked(srv, email.IDStrings(messageIDs), add, remove)
}

func setFlaggedGmailREST(rep report.Reporter, config *Config, messageIDs []email.ID, flagged bool) error {
	if len(messageIDs) == 0 {
		return nil
	}
	srv, err := GetGmailService(rep, config)
	if err != nil {
		return err
	}
	return setFlaggedGmail(srv, messageIDs, flagged)
}

// DeleteMessages permanently deletes messages; they do not pass through Trash.
func (c *client) DeleteMessages(messageIDs []email.ID, _ label.Folder) error {
	if len(messageIDs) == 0 {
		return nil
	}
	srv, err := GetGmailService(c.rep, c.config)
	if err != nil {
		return err
	}
	return batchDeleteChunked(srv, email.IDStrings(messageIDs))
}
