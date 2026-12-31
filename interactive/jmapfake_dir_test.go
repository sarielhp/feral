package interactive

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/report"
)

// newFakeJMAPFromDir serves a directory tree as JMAP mailboxes and messages.
// Directories become mailboxes with their parent hierarchy, standard top-level
// names reuse the standard mailbox roles, and files become messages whose
// bodies are read lazily from disk. All changes stay in memory.
func newFakeJMAPFromDir(t *testing.T, user, rootDir string) *fakeJMAP {
	t.Helper()
	absRoot, absErr := filepath.Abs(rootDir)
	if absErr != nil {
		t.Fatal(absErr)
	}
	f := &fakeJMAP{t: t, user: user, mailbox: maps.Clone(fakeMailboxes), parents: map[string]any{},
		raws: map[string]string{}, diskPaths: map[string]string{},
		messages: map[string]fakeMessage{}, in: map[string]map[string]bool{}}
	dirIDs := map[string]string{absRoot: ""}
	standardIDs := map[string]string{}
	for id, name := range fakeMailboxes {
		standardIDs[strings.ToLower(name)] = id
	}
	nextID := 0
	walkErr := filepath.WalkDir(absRoot, func(p string, d fs.DirEntry, entryErr error) error {
		if entryErr != nil {
			return entryErr
		}
		if d.IsDir() {
			if p == absRoot {
				return nil
			}
			id := ""
			parentID := dirIDs[filepath.Dir(p)]
			if parentID == "" {
				id = standardIDs[strings.ToLower(d.Name())]
			}
			if id == "" {
				nextID++
				id = fmt.Sprintf("mb-dir-%d", nextID)
				f.mailbox[id] = d.Name()
				f.parents[id] = parentID
			}
			dirIDs[p] = id
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		mailboxID := dirIDs[filepath.Dir(p)]
		if mailboxID == "" {
			return nil
		}
		msgID := fmt.Sprintf("dir-%d", len(f.messages)+1)
		m, msgErr := readDirMessage(msgID, p)
		if msgErr != nil {
			return msgErr
		}
		f.messages[msgID] = m
		f.diskPaths[msgID] = p
		f.in[msgID] = map[string]bool{mailboxID: true}
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	f.serve(t)
	return f
}

// readDirMessage reads only the headers of a message file, so a large corpus
// is never loaded into memory just to build a listing.
func readDirMessage(id, filePath string) (fakeMessage, error) {
	fh, openErr := os.Open(filePath)
	if openErr != nil {
		return fakeMessage{}, openErr
	}
	defer func() { _ = fh.Close() }()
	msg, readErr := mail.ReadMessage(io.LimitReader(fh, 128<<10))
	if readErr != nil {
		return fakeMessage{}, readErr
	}
	msgDate, parseErr := mail.ParseDate(msg.Header.Get("Date"))
	if parseErr != nil {
		info, statErr := os.Stat(filePath)
		if statErr == nil {
			msgDate = info.ModTime()
		}
		if statErr != nil {
			msgDate = time.Now()
		}
	}
	return fakeMessage{id: id, subject: msg.Header.Get("Subject"), from: msg.Header.Get("From"), date: msgDate}, nil
}

func writeSourceFiles(t *testing.T, root string, files map[string][]byte) {
	t.Helper()
	for rel, data := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		mkdirErr := os.MkdirAll(filepath.Dir(p), 0o700)
		if mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
		writeErr := os.WriteFile(p, data, 0o600)
		if writeErr != nil {
			t.Fatal(writeErr)
		}
	}
}

func snapshotTree(t *testing.T, root string) map[string][]byte {
	t.Helper()
	snapshot := map[string][]byte{}
	walkErr := filepath.WalkDir(root, func(p string, d fs.DirEntry, entryErr error) error {
		if entryErr != nil {
			return entryErr
		}
		if d.IsDir() {
			return nil
		}
		data, readErr := os.ReadFile(p)
		if readErr != nil {
			return readErr
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return relErr
		}
		snapshot[rel] = data
		return nil
	})
	if walkErr != nil {
		t.Fatal(walkErr)
	}
	return snapshot
}

func rawIDFor(t *testing.T, raws map[email.ID][]byte, want []byte, name string) email.ID {
	t.Helper()
	for id, raw := range raws {
		if bytes.Equal(raw, want) {
			return id
		}
	}
	t.Fatalf("%s: no downloaded message has the expected bytes", name)
	return ""
}

func TestFakeJMAPFromDir_OverlayAndFaults(t *testing.T) {
	srcDir := t.TempDir()
	const me = "dir@example.com"
	m1 := rawMessage("m1", "Ann <ann@example.com>", me, "First", "", "Body one.")
	m2 := rawMessage("m2", "Bob <bob@example.com>", me, "Second", "", "Body two.")
	m3 := rawMessage("m3", "Cy <cy@example.com>", me, "Third", "", "Body three.")
	writeSourceFiles(t, srcDir, map[string][]byte{
		"Inbox/m1.eml":         []byte(m1),
		"Inbox/m2.eml":         []byte(m2),
		"Work/Projects/m3.eml": []byte(m3),
	})
	before := snapshotTree(t, srcDir)
	srv := newFakeJMAPFromDir(t, me, srcDir)
	acc := cfg_acc.AccountConfig{
		Name: "dir", Type: "jmap", Username: me, Password: "fake-token",
		SessionURL: srv.srv.URL + "/session", SpamFolder: "Junk", ReceivedFolder: "Archive",
	}
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir(), ConfigDir: t.TempDir()}}
	client, err := mailops.NewMailClient(acc, cfg, report.Discard())
	if err != nil {
		t.Fatal(err)
	}
	labels, err := client.GetMatchingLabels("")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Inbox", "Work/Projects"} {
		if !slices.Contains(labels, want) {
			t.Errorf("GetMatchingLabels(\"\") = %v, missing %q", labels, want)
		}
	}
	inboxIDs, err := client.FetchAndDownloadEmails(label.FromServer("Inbox"), "dir")
	if err != nil {
		t.Fatal(err)
	}
	if len(inboxIDs) != 2 {
		t.Fatalf("Inbox holds %d message(s), want 2: %v", len(inboxIDs), inboxIDs)
	}
	inboxRaws := make(map[email.ID][]byte, len(inboxIDs))
	for _, id := range inboxIDs {
		raw, rawErr := client.GetRawMessage(id)
		if rawErr != nil {
			t.Fatalf("GetRawMessage(%s): %v", id, rawErr)
		}
		inboxRaws[id] = raw
	}
	id1 := rawIDFor(t, inboxRaws, []byte(m1), "m1")
	id2 := rawIDFor(t, inboxRaws, []byte(m2), "m2")
	if moveErr := client.MoveEmail([]email.ID{id1}, label.FromServer("Inbox"), label.FromServer("Work/Projects")); moveErr != nil {
		t.Fatal(moveErr)
	}
	if delErr := client.DeleteMessages([]email.ID{id2}, label.FromServer("Inbox")); delErr != nil {
		t.Fatal(delErr)
	}
	remaining, err := client.FetchAndDownloadEmails(label.FromServer("Inbox"), "inbox-after")
	if err != nil {
		t.Fatal(err)
	}
	if len(remaining) != 0 {
		t.Errorf("Inbox after move and delete holds %d message(s), want 0", len(remaining))
	}
	workIDs, err := client.FetchAndDownloadEmails(label.FromServer("Work/Projects"), "work")
	if err != nil {
		t.Fatal(err)
	}
	if len(workIDs) != 2 {
		t.Fatalf("Work/Projects holds %d message(s), want 2: %v", len(workIDs), workIDs)
	}
	workRaws := make(map[email.ID][]byte, len(workIDs))
	for _, id := range workIDs {
		raw, rawErr := client.GetRawMessage(id)
		if rawErr != nil {
			t.Fatalf("GetRawMessage(%s): %v", id, rawErr)
		}
		workRaws[id] = raw
	}
	rawIDFor(t, workRaws, []byte(m1), "moved m1")
	rawIDFor(t, workRaws, []byte(m3), "m3")
	srv.SetFault(func(method string) (int, string) {
		if method == "Email/query" {
			return http.StatusServiceUnavailable, `{"type":"serviceUnavailable","status":503,"detail":"injected fault"}`
		}
		return 0, ""
	})
	if _, queryErr := client.FetchAndDownloadEmails(label.FromServer("Inbox"), "fault"); queryErr == nil {
		t.Fatal("FetchAndDownloadEmails under an Email/query fault returned nil error")
	}
	after := snapshotTree(t, srcDir)
	if !maps.EqualFunc(before, after, bytes.Equal) {
		t.Fatalf("source directory changed: %d file(s) before, %d after", len(before), len(after))
	}
}
