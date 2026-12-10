package imap

import (
	"errors"
	"fmt"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// unsupported is every mutator's answer: this backend is read-only by
// construction in version 1, so a caller that reaches the backend
// directly -- bypassing the read-only decorator the factory wraps it
// in -- still cannot change anything on the server. There is no
// mutation to simulate here and none to half-do.
func unsupported(op string) error {
	return fmt.Errorf("imap: %s: %w", op, errors.ErrUnsupported)
}

func (c *client) RenameLabel(label.Folder, label.Folder) error { return unsupported("rename folder") }

func (c *client) FixLabels() error { return unsupported("fix folders") }

func (c *client) DeleteLabel(label.Folder) error { return unsupported("delete folder") }

func (c *client) EnsureLabelExists(label.Folder) error { return unsupported("create folder") }

func (c *client) MoveEmail([]email.ID, label.Folder, label.Folder) error {
	return unsupported("move message")
}

func (c *client) CopyEmail([]email.ID, label.Folder, label.Folder) error {
	return unsupported("copy message")
}

func (c *client) MarkAsRead([]email.ID) error { return unsupported("mark message read") }

func (c *client) MarkAsUnread([]email.ID) error { return unsupported("mark message unread") }

func (c *client) SetFlagged([]email.ID, bool) error { return unsupported("set message flagged") }

func (c *client) MoveToInbox([]email.ID, label.Folder) error {
	return unsupported("move message to inbox")
}

func (c *client) UploadRawEmail([]byte, label.Folder) (email.ID, error) {
	return "", unsupported("upload message")
}

func (c *client) DeleteMessages([]email.ID, label.Folder) error {
	return unsupported("delete message")
}

func (c *client) ReportSpam([]email.ID, label.Folder) error {
	return unsupported("report spam")
}

func (c *client) MoveAllSpam(label.Folder) error { return unsupported("move all spam") }

func (c *client) DeleteAllSpam() error { return unsupported("delete all spam") }

// ShowPoliticalSpam is unsupported even as an audit (act=false): the
// audit would read the spam folder through this backend's
// FetchAndDownloadEmails, and returning an audit-shaped answer the
// other backends produce is a feature, not a read. Version 1 reports
// the read-only limit plainly instead.
func (c *client) ShowPoliticalSpam(bool) error { return unsupported("political spam") }

func (c *client) LearnSpam() error { return unsupported("learn spam") }

func (c *client) CheckAndApplyRules([]email.ID, label.Folder, string) ([]email.ID, error) {
	return nil, unsupported("apply rules")
}

func (c *client) ExportRules() error { return unsupported("export rules") }

func (c *client) DeleteFilter(string) error { return unsupported("delete filter") }

func (c *client) SendEmail([]byte) error { return unsupported("send message") }
