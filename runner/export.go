package runner

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"

	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/cli"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

type exportItem struct {
	ID      email.ID
	Subject string
	From    string
	Date    time.Time
	Raw     []byte
}

// RunExport exports an email or conversation thread into mbox or eml format.
func RunExport(out io.Writer, config *cfg_g.Config, opts cli.ExportOptions, rep report.Reporter) error {
	client, acc, targetID, rawBytes, _, err := findMessageAcrossAccounts(config, opts.Account, opts.MessageID, rep)
	if err != nil {
		return err
	}

	var items []exportItem
	if opts.Single {
		em := email.ParseReader(bytes.NewReader(rawBytes), targetID, "")
		subj, from, dt := "", "", time.Time{}
		if em != nil {
			subj, from, dt = em.Subject, em.FromRaw, em.EmailDate
		}
		items = []exportItem{{ID: targetID, Subject: subj, From: from, Date: dt, Raw: rawBytes}}
	} else {
		items, err = collectThreadItems(config, acc, client, targetID, rawBytes)
		if err != nil {
			return err
		}
	}

	if opts.DryRun {
		return previewExportDryRun(out, items, opts.Format)
	}

	if opts.Format == "eml" {
		return writeEML(out, items, opts.Output, rep)
	}
	return writeMBox(out, items, opts.Output, rep)
}

func previewExportDryRun(out io.Writer, items []exportItem, format string) error {
	fmt.Fprintf(out, "[DRY-RUN] Would export %d message(s) in %s format:\n", len(items), format)
	for i, item := range items {
		dateStr := item.Date.Format(time.RFC3339)
		if item.Date.IsZero() {
			dateStr = "unknown-date"
		}
		fmt.Fprintf(out, "  [%d/%d] %s | From: %s | Subject: %s (%d bytes)\n",
			i+1, len(items), dateStr, item.From, item.Subject, len(item.Raw))
	}
	return nil
}

func collectThreadItems(config *cfg_g.Config, acc cfg_acc.AccountConfig, client mailclient.MailClient, targetID email.ID, rawBytes []byte) ([]exportItem, error) {
	targetEmail := email.ParseReader(bytes.NewReader(rawBytes), targetID, "")
	if targetEmail == nil {
		return []exportItem{{ID: targetID, Raw: rawBytes}}, nil
	}

	dlDir := accountCacheDir(config, acc)
	if dlDir.IsZero() {
		return []exportItem{{ID: targetID, Subject: targetEmail.Subject, From: targetEmail.FromRaw, Date: targetEmail.EmailDate, Raw: rawBytes}}, nil
	}

	pool := loadAccountEmailPool(dlDir, targetEmail)
	roots := email.BuildThreadTree(pool)
	threadEmails := extractThreadEmails(roots, targetEmail)
	if len(threadEmails) == 0 {
		threadEmails = []*email.Email{targetEmail}
	}

	sort.Slice(threadEmails, func(i, j int) bool {
		return threadEmails[i].EmailDate.Before(threadEmails[j].EmailDate)
	})

	return resolveExportItems(dlDir, client, targetID, rawBytes, threadEmails), nil
}

func loadAccountEmailPool(dlDir cachedir.Account, targetEmail *email.Email) []email.Email {
	var pool []email.Email
	seenTarget := false
	msg.ForEachID(dlDir, func(id email.ID) bool {
		em, err := msg.CachedEmail(dlDir, id)
		if err == nil && em != nil {
			if em.ID == targetEmail.ID {
				seenTarget = true
			}
			pool = append(pool, *em)
		}
		return false
	})
	if !seenTarget {
		pool = append(pool, *targetEmail)
	}
	return pool
}

func extractThreadEmails(roots []*email.ThreadNode, target *email.Email) []*email.Email {
	for _, root := range roots {
		if nodeMatchesTarget(root, target) {
			return collectSubtreeEmails(root)
		}
	}
	return nil
}

func nodeMatchesTarget(node *email.ThreadNode, target *email.Email) bool {
	if node.Email.ID == target.ID || (target.MessageID != "" && node.Email.MessageID == target.MessageID) {
		return true
	}
	for _, child := range node.Children {
		if nodeMatchesTarget(child, target) {
			return true
		}
	}
	return false
}

func collectSubtreeEmails(node *email.ThreadNode) []*email.Email {
	emails := []*email.Email{node.Email}
	for _, child := range node.Children {
		emails = append(emails, collectSubtreeEmails(child)...)
	}
	return emails
}

func resolveExportItems(dlDir cachedir.Account, client mailclient.MailClient, targetID email.ID, targetRaw []byte, threadEmails []*email.Email) []exportItem {
	var items []exportItem
	for _, em := range threadEmails {
		// Only the target itself may use targetRaw. A member whose bytes can
		// be read from neither the cache nor the server is skipped, with a
		// warning: exporting it with the target's bytes would put the target
		// message into the export again under this member's identity.
		var raw []byte
		switch {
		case em.ID == targetID:
			raw = targetRaw
		default:
			if data, err := msg.Read(dlDir, em.ID); err == nil && len(data) > 0 {
				raw = data
				break
			}
			if client == nil {
				slog.Warn("skipping unreadable thread member in export", slog.String("id", string(em.ID)))
				break
			}
			remoteData, rErr := client.GetRawMessage(em.ID)
			if rErr == nil && len(remoteData) > 0 {
				raw = remoteData
				break
			}
			slog.Warn("skipping unreadable thread member in export", slog.String("id", string(em.ID)), slog.Any("error", rErr))
		}
		if len(raw) > 0 {
			items = append(items, exportItem{
				ID:      em.ID,
				Subject: em.Subject,
				From:    em.FromRaw,
				Date:    em.EmailDate,
				Raw:     raw,
			})
		}
	}
	return items
}

func writeMBox(out io.Writer, items []exportItem, outputPath string, rep report.Reporter) error {
	dest := out
	if outputPath != "" {
		f, err := os.Create(outputPath)
		if err != nil {
			return fmt.Errorf("creating mbox file %q: %w", outputPath, err)
		}
		defer f.Close()
		dest = f
	}

	for _, item := range items {
		if err := writeMboxEntry(dest, item); err != nil {
			return err
		}
	}

	if outputPath != "" {
		rep.Successf("Exported %d message(s) to %s", len(items), outputPath)
	}
	return nil
}

// writeMboxEntry writes one message as an RFC 4155 entry: the "From " envelope
// line, the RD-escaped message, and the blank line that separates entries.
func writeMboxEntry(dest io.Writer, item exportItem) error {
	sender := extractSenderEmail(item.From)
	dateStr := item.Date.Format(time.ANSIC)
	if item.Date.IsZero() {
		dateStr = time.Now().UTC().Format(time.ANSIC)
	}
	if _, err := fmt.Fprintf(dest, "From %s %s\n", sender, dateStr); err != nil {
		return err
	}
	if err := writeMboxRDEscaped(dest, item.Raw); err != nil {
		return err
	}
	_, err := fmt.Fprintln(dest)
	return err
}

func writeMboxRDEscaped(w io.Writer, raw []byte) error {
	lines := bytes.Split(raw, []byte("\n"))
	for i, line := range lines {
		trimmed := bytes.TrimRight(line, "\r")
		if isFromLine(trimmed) {
			if _, err := w.Write([]byte(">")); err != nil {
				return err
			}
		}
		if _, err := w.Write(trimmed); err != nil {
			return err
		}
		if i < len(lines)-1 || len(line) > 0 {
			if _, err := w.Write([]byte("\n")); err != nil {
				return err
			}
		}
	}
	return nil
}

func isFromLine(line []byte) bool {
	l := line
	for len(l) > 0 && l[0] == '>' {
		l = l[1:]
	}
	return bytes.HasPrefix(l, []byte("From "))
}

func extractSenderEmail(fromRaw string) string {
	if addr, err := email.ParseAddress(fromRaw); err == nil && addr != nil && addr.Address != "" {
		return addr.Address
	}
	trimmed := strings.TrimSpace(fromRaw)
	if trimmed != "" {
		return trimmed
	}
	return "MAILER-DAEMON"
}

// AppendMboxEntries appends raw RFC 822 messages to the mbox file at path,
// creating it when it does not exist, and returns how many were written.
//
// It appends rather than replaces, so repeated exports accumulate into one
// corpus; `feral mbox merge` is what deduplicates. Each entry's envelope
// needs a sender and a date, which are read back out of the message itself.
func AppendMboxEntries(path string, raws [][]byte) (int, error) {
	if len(raws) == 0 {
		return 0, nil
	}
	// O_RDWR, not O_WRONLY: separateFromExistingTail reads the last byte.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o644)
	if err != nil {
		return 0, fmt.Errorf("opening mbox file %q: %w", path, err)
	}
	defer f.Close()

	if err := separateFromExistingTail(f); err != nil {
		return 0, fmt.Errorf("appending to mbox file %q: %w", path, err)
	}

	for i, raw := range raws {
		if err := writeMboxEntry(f, exportItemFromRaw(raw)); err != nil {
			return i, fmt.Errorf("writing to mbox file %q: %w", path, err)
		}
	}
	return len(raws), nil
}

// separateFromExistingTail ends the last line of a file that does not end in a
// newline, so an appended entry begins on a line of its own. Every file this
// writer has produced already ends in one.
func separateFromExistingTail(f *os.File) error {
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if fi.Size() == 0 {
		return nil
	}
	last := make([]byte, 1)
	if _, readErr := f.ReadAt(last, fi.Size()-1); readErr != nil {
		return readErr
	}
	if last[0] == '\n' {
		return nil
	}
	_, err = f.Write([]byte("\n"))
	return err
}

// exportItemFromRaw builds the envelope data an mbox entry needs out of the
// message itself. A message that will not parse is still written, with the
// fallback sender and the current time.
func exportItemFromRaw(raw []byte) exportItem {
	item := exportItem{Raw: raw}
	if em := email.ParseReader(bytes.NewReader(raw), "", ""); em != nil {
		item.Subject = em.Subject
		item.From = em.FromRaw
		item.Date = em.EmailDate
	}
	return item
}

func writeEML(out io.Writer, items []exportItem, outputDir string, rep report.Reporter) error {
	if outputDir == "" {
		if len(items) == 1 {
			_, err := out.Write(items[0].Raw)
			return err
		}
		return fmt.Errorf("exporting multiple messages in eml format requires -o/--output <directory>")
	}

	if err := os.MkdirAll(outputDir, 0755); err != nil {
		return fmt.Errorf("creating output directory %q: %w", outputDir, err)
	}

	for i, item := range items {
		// The running number keeps the thread's order; the rest is the name
		// the TUI's save gives the same message.
		filename := fmt.Sprintf("%03d_%s.eml", i+1, email.MessageFileStem(item.ID, item.Date))
		filePath := filepath.Join(outputDir, filename)
		if err := os.WriteFile(filePath, item.Raw, 0644); err != nil {
			return fmt.Errorf("writing %s: %w", filePath, err)
		}
	}

	rep.Successf("Exported %d message(s) to %s/", len(items), outputDir)
	return nil
}
