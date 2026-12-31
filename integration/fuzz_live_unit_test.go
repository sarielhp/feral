package integration

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// fuzzFakeServer is a small stateful server standing in for a real backend
// so the fuzz model tests run offline. It models both label-style accounts
// (same IDs across folders, copy shares the ID, delete removes everywhere)
// and folder-style accounts (Outlook: copy and move mint IDs, delete removes
// only from the named folder).
type fuzzFakeServer struct {
	folderStyle bool
	folders     map[string][]email.ID
	messages    map[email.ID][]byte
	nextID      int
}

func newFuzzFakeServer(backendType string) *fuzzFakeServer {
	return &fuzzFakeServer{
		folderStyle: isFolderStyle(backendType),
		folders:     make(map[string][]email.ID),
		messages:    make(map[email.ID][]byte),
	}
}

func (s *fuzzFakeServer) mintID() email.ID {
	s.nextID++
	return email.ID(fmt.Sprintf("fuzz-msg-%d", s.nextID))
}

func (s *fuzzFakeServer) folderIDs(folder string) []email.ID {
	ids := s.folders[folder]
	out := make([]email.ID, len(ids))
	copy(out, ids)
	return out
}

func (s *fuzzFakeServer) appendID(folder string, id email.ID) {
	for _, existing := range s.folders[folder] {
		if existing == id {
			return
		}
	}
	s.folders[folder] = append(s.folders[folder], id)
}

func (s *fuzzFakeServer) removeFrom(folder string, id email.ID) bool {
	ids := s.folders[folder]
	for i, existing := range ids {
		if existing == id {
			s.folders[folder] = append(ids[:i], ids[i+1:]...)
			return true
		}
	}
	return false
}

type fuzzFakeClient struct {
	*mailclient.MockMailClient
	server      *fuzzFakeServer
	cfg         *cfg_g.Config
	backendType string
	read        map[email.ID]bool
	flagged     map[email.ID]bool
}

var _ mailclient.MailClient = (*fuzzFakeClient)(nil)

func newFuzzFakeClient(server *fuzzFakeServer, backendType, cacheDir string) *fuzzFakeClient {
	cfg := &cfg_g.Config{}
	cfg.CacheRoot = cacheDir
	cfg.AccountCache = cachedir.At(cacheDir)
	return &fuzzFakeClient{
		MockMailClient: &mailclient.MockMailClient{Cfg: cfg, BackendTypeVal: backendType},
		server:         server,
		cfg:            cfg,
		backendType:    backendType,
		read:           make(map[email.ID]bool),
		flagged:        make(map[email.ID]bool),
	}
}

func (c *fuzzFakeClient) Config() *cfg_g.Config { return c.cfg }

func (c *fuzzFakeClient) BackendType() string { return c.backendType }

func (c *fuzzFakeClient) EnsureLabelExists(name label.Folder) error {
	if _, ok := c.server.folders[name.String()]; !ok {
		c.server.folders[name.String()] = nil
	}
	return nil
}

func (c *fuzzFakeClient) DeleteLabel(name label.Folder) error {
	delete(c.server.folders, name.String())
	return nil
}

func (c *fuzzFakeClient) UploadRawEmail(rawBytes []byte, target label.Folder) (email.ID, error) {
	id := c.server.mintID()
	c.server.messages[id] = append([]byte(nil), rawBytes...)
	c.server.appendID(target.String(), id)
	return id, nil
}

func (c *fuzzFakeClient) FetchAndDownloadEmails(folder label.Folder, _ string) ([]email.ID, error) {
	ids := c.server.folderIDs(folder.String())
	if c.cfg != nil && !c.cfg.AccountCache.IsZero() {
		if err := folderindex.ReplaceAll(c.cfg.AccountCache, folder.String(), ids); err != nil {
			return nil, err
		}
	}
	return ids, nil
}

func (c *fuzzFakeClient) GetRawMessage(msgID email.ID) ([]byte, error) {
	raw, ok := c.server.messages[msgID]
	if !ok {
		return nil, fmt.Errorf("fuzz fake: no message %q", msgID)
	}
	return append([]byte(nil), raw...), nil
}

func (c *fuzzFakeClient) GetMessageSummariesBatch(msgIDs []email.ID) ([]*email.Email, error) {
	out := make([]*email.Email, len(msgIDs))
	failed := 0
	for i, id := range msgIDs {
		raw, ok := c.server.messages[id]
		if !ok {
			failed++
			continue
		}
		parsed := email.ParseReader(bytes.NewReader(raw), id, "")
		if parsed == nil {
			failed++
			continue
		}
		parsed.Flagged = c.flagged[id]
		out[i] = parsed
	}
	if failed > 0 {
		return out, fmt.Errorf("fuzz fake: %d of %d summaries missing", failed, len(msgIDs))
	}
	return out, nil
}

func (c *fuzzFakeClient) MoveEmail(messageIDs []email.ID, source, dest label.Folder) error {
	for _, id := range messageIDs {
		raw, ok := c.server.messages[id]
		if !ok {
			return fmt.Errorf("fuzz fake: no message %q to move", id)
		}
		if !c.server.removeFrom(source.String(), id) {
			return fmt.Errorf("fuzz fake: message %q is not in %q", id, source.String())
		}
		newID := id
		if c.server.folderStyle {
			newID = c.server.mintID()
			c.server.messages[newID] = raw
		}
		c.server.appendID(dest.String(), newID)
	}
	return nil
}

func (c *fuzzFakeClient) CopyEmail(messageIDs []email.ID, _, dest label.Folder) error {
	for _, id := range messageIDs {
		raw, ok := c.server.messages[id]
		if !ok {
			return fmt.Errorf("fuzz fake: no message %q to copy", id)
		}
		newID := id
		if c.server.folderStyle {
			newID = c.server.mintID()
			c.server.messages[newID] = raw
		}
		c.server.appendID(dest.String(), newID)
	}
	return nil
}

func (c *fuzzFakeClient) setFlag(state map[email.ID]bool, messageIDs []email.ID, value bool) error {
	for _, id := range messageIDs {
		if _, ok := c.server.messages[id]; !ok {
			return fmt.Errorf("fuzz fake: no message %q", id)
		}
		state[id] = value
	}
	return nil
}

func (c *fuzzFakeClient) MarkAsRead(messageIDs []email.ID) error {
	return c.setFlag(c.read, messageIDs, true)
}

func (c *fuzzFakeClient) MarkAsUnread(messageIDs []email.ID) error {
	return c.setFlag(c.read, messageIDs, false)
}

func (c *fuzzFakeClient) SetFlagged(messageIDs []email.ID, flagged bool) error {
	return c.setFlag(c.flagged, messageIDs, flagged)
}

func (c *fuzzFakeClient) DeleteMessages(messageIDs []email.ID, folder label.Folder) error {
	for _, id := range messageIDs {
		if c.server.folderStyle {
			c.server.removeFrom(folder.String(), id)
			delete(c.server.messages, id)
			continue
		}
		for name := range c.server.folders {
			c.server.removeFrom(name, id)
		}
		delete(c.server.messages, id)
	}
	return nil
}

func TestLiveFuzzModelOffline(t *testing.T) {
	for _, backendType := range []string{"gmail", "outlook"} {
		for _, seed := range []uint64{1, 2, 3} {
			t.Run(fmt.Sprintf("%s/seed_%d", backendType, seed), func(t *testing.T) {
				server := newFuzzFakeServer(backendType)
				client := newFuzzFakeClient(server, backendType, t.TempDir())
				coldBuilder := func() mailclient.MailClient {
					return newFuzzFakeClient(server, backendType, t.TempDir())
				}
				runLiveFuzzModel(t, client, backendType, seed, 30, 0, coldBuilder)
			})
		}
	}
}

func TestLiveFuzzMessagesOffline(t *testing.T) {
	for _, seed := range []uint64{1, 2} {
		t.Run(fmt.Sprintf("seed_%d", seed), func(t *testing.T) {
			server := newFuzzFakeServer("gmail")
			client := newFuzzFakeClient(server, "gmail", t.TempDir())
			folder := runFolder("fuzz_msg_offline")
			cleanupFolders(t, client, folder)
			if err := client.EnsureLabelExists(label.FromServer(folder)); err != nil {
				t.Fatalf("creating folder %q: %v", folder, err)
			}
			runLiveFuzzMessages(t, client, folder, seed, 12, 0)
		})
	}
}
