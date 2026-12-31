package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/pgp"
)

// deliverOriginal runs a reply's or forward's fetch and hands the message to
// the model, returning the command that opens the editor.
func deliverOriginal(t *testing.T, m *tuiModel, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a command")
	}
	fetched, ok := cmd().(originalFetchedMsg)
	if !ok {
		t.Fatal("the original was not fetched in the background")
	}
	_, next := m.Update(fetched)
	return next
}

func processedForForward(raw []byte) pgp.Result {
	return pgp.Process(context.Background(), raw, pgp.Options{Verify: true, Decrypt: true})
}

// stalledClient answers for a message only once it is released.
type stalledClient struct {
	*mailclient.MockMailClient
	release chan struct{}
}

func (c stalledClient) GetRawMessage(id email.ID) ([]byte, error) {
	<-c.release
	return c.MockMailClient.GetRawMessage(id)
}

func stalledModel(t *testing.T) (*tuiModel, chan struct{}) {
	t.Helper()
	m := listModel(t)
	mock, ok := m.client.(*mailclient.MockMailClient)
	if !ok {
		t.Fatal("listModel's client is not a mock")
	}
	mock.Cfg.AccountCache = cachedir.At(t.TempDir())
	mock.RawMessages = map[email.ID][]byte{m.currentEmailID(): []byte(replyFixtureRaw)}
	release := make(chan struct{})
	m.client = stalledClient{mock, release}
	return m, release
}

// The message was fetched inside Update, so a slow server froze the screen.
func TestReplyAndForwardDoNotWaitForTheServerOnTheUpdateLoop(t *testing.T) {
	for _, k := range []string{"r", "g", "b"} {
		t.Run(k, func(t *testing.T) {
			m, release := stalledModel(t)
			got := make(chan tea.Cmd, 1)
			go func() {
				_, cmd := m.Update(key(k))
				got <- cmd
			}()
			var cmd tea.Cmd
			select {
			case cmd = <-got:
			case <-time.After(5 * time.Second):
				close(release)
				<-got
				t.Fatal("the key waited for the server")
			}
			if m.showLoad != loadFetchingOriginal {
				t.Errorf("notice = %q", m.showLoad)
			}
			close(release)
			if deliverOriginal(t, m, cmd) == nil || m.showLoad != "" {
				t.Errorf("no editor opened once the message came; notice %q", m.showLoad)
			}
		})
	}
}

// Esc gives the reply up: a message that arrives later opens nothing, and one
// asked for since is the one that opens.
func TestDismissedReplyOpensNoEditor(t *testing.T) {
	m, release := stalledModel(t)
	close(release)
	_, reply := m.Update(key("r"))
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.showLoad != "" || m.originalWait != 0 {
		t.Fatalf("Esc left the wait: notice %q", m.showLoad)
	}
	_, forward := m.Update(key("b"))
	if deliverOriginal(t, m, reply) != nil {
		t.Error("a dismissed reply opened an editor")
	}
	if deliverOriginal(t, m, forward) == nil {
		t.Error("the forward asked for afterwards did not open")
	}
}

// A mail check landing meanwhile leaves the notice, and a failure is shown.
func TestReplyWaitOutlivesAMailCheckAndReportsFailure(t *testing.T) {
	m, release := stalledModel(t)
	close(release)
	if c, ok := m.client.(stalledClient); ok {
		c.FailOn = map[string]error{"GetRawMessage": errors.New("server gone")}
	}
	_, cmd := m.Update(key("r"))
	m.endFetchLoad()
	if m.showLoad != loadFetchingOriginal {
		t.Error("a mail check took the notice down")
	}
	m.Update(deliverOriginal(t, m, cmd)())
	if m.err == nil || !strings.Contains(m.err.Error(), "server gone") {
		t.Errorf("err = %v, want the failed fetch", m.err)
	}
}
