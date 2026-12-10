package imap

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
)

// failDial replaces the seam with a dial that always fails, as a dead
// server or a refused connection would present.
func failDial(t *testing.T) {
	t.Helper()
	original := dial
	dial = func(context.Context, string) (*imapclient.Client, error) {
		return nil, errors.New("dial boom")
	}
	t.Cleanup(func() { dial = original })
}

// A failed download is never cached: the cache is read back as the
// message forever after, so a body that did not arrive whole must not
// be stored as one.
func TestFailedDownloadNeverCached(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("real", "a@example.com"), at)

	live := h.newTestClient(t)
	ids, err := live.LatestInboxIDs(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}

	// A fresh client over the same cache, with no live connection yet:
	// the first client's connection would simply be reused and the
	// failing dial never reached.
	failDial(t)
	config := &cfg_g.Config{AccountCache: live.cacheDir(), Policy: cfg_g.Policy{Limit: 100}}
	account := cfg_acc.AccountConfig{Name: "test", Type: "imap", Username: testUsername, Password: testPassword, IMAPHost: h.addr}
	cold := NewClient(account, config, report.Discard()).(*client)
	if _, err := cold.GetRawMessageContext(context.Background(), ids[0]); err == nil {
		t.Fatal("GetRawMessageContext with a failing dial returned nil")
	}
	if exists, _ := msg.Exists(cold.cacheDir(), ids[0]); exists {
		t.Error("a failed download was cached")
	}
}

// A download that is not a message -- the server holds bytes with no
// header field -- is refused and never cached, however it got there.
func TestNonMessageDownloadNeverCached(t *testing.T) {
	h := startMemServer(t)
	at := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", "this is not a message at all\r\n\r\nno headers here\r\n", at)

	client := h.newTestClient(t)
	ids, err := client.LatestInboxIDs(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, downloadErr := client.GetRawMessageContext(context.Background(), ids[0]); downloadErr == nil {
		t.Fatal("downloading a non-message returned nil")
	}
	if exists, _ := msg.Exists(client.cacheDir(), ids[0]); exists {
		t.Error("a non-message download was cached")
	}
	// The batch path applies the same rule.
	batch, err := client.GetRawMessagesBatchContext(context.Background(), ids)
	if err == nil {
		t.Fatal("batch download of a non-message returned nil")
	}
	for _, raw := range batch {
		if raw != nil {
			t.Errorf("batch returned %q for a non-message", raw)
		}
	}
}

// A listing that fails keeps the folder index it had: recording an
// empty or partial folder would make the listing screens show mail
// gone that is still on the server.
func TestFailedListingKeepsFolderIndex(t *testing.T) {
	h := startMemServer(t)
	h.appendMessage(t, "INBOX", rawMessage("real", "a@example.com"), time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC))

	client := h.newTestClient(t)
	seeded := []email.ID{"seeded-1", "seeded-2"}
	if err := folderindex.ReplaceAll(client.cacheDir(), "INBOX", seeded); err != nil {
		t.Fatal(err)
	}

	failDial(t)
	if _, err := client.FetchAndDownloadEmails(label.FromServer("INBOX"), ""); err == nil {
		t.Fatal("FetchAndDownloadEmails with a failing dial returned nil")
	}
	got, err := folderindex.IDs(client.cacheDir(), "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(got) != fmt.Sprint(seeded) {
		t.Errorf("folder index after a failed listing = %v, want the seeded %v", got, seeded)
	}
}

// A server that accepts the connection and then never speaks must end
// at the caller's deadline, not hang the read.
func TestStalledServerHonoursDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	held := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			held <- conn
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		select {
		case conn := <-held:
			_ = conn.Close()
		default:
		}
	})

	original := dial
	dial = func(ctx context.Context, addr string) (*imapclient.Client, error) {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return imapclient.DialInsecure(addr, nil)
	}
	t.Cleanup(func() { dial = original })

	h := &memHarness{addr: listener.Addr().String()}
	client := h.newTestClient(t)
	id, err := mintID("INBOX", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = client.GetRawMessageContext(ctx, id)
	if err == nil {
		t.Fatal("reading from a stalled server returned nil")
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("stalled read took %v; the deadline was not honoured", took)
	}
	if !errors.Is(err, context.DeadlineExceeded) && !strings.Contains(err.Error(), "deadline") && !strings.Contains(err.Error(), "context") {
		t.Errorf("stalled read error = %v, want a deadline failure", err)
	}
	if exists, _ := msg.Exists(client.cacheDir(), id); exists {
		t.Error("a stalled download was cached")
	}
}

// A failed finder call is an error, never a nil with an empty answer
// (which the caller would read as "the server has no candidates"), and
// nothing reaches the cache -- the finder downloads no body. A failing
// dial stands in for the fault here, as above.
func TestConversationFinderFailureIsAnErrorAndCachesNothing(t *testing.T) {
	h := startMemServer(t)
	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	h.appendMessage(t, "INBOX", rawMessage("real", "a@example.com"), base)
	live := h.newTestClient(t)
	ids, err := live.LatestInboxIDs(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}

	failDial(t)
	config := &cfg_g.Config{AccountCache: live.cacheDir(), Policy: cfg_g.Policy{Limit: 100}}
	account := cfg_acc.AccountConfig{Name: "test", Type: "imap", Username: testUsername, Password: testPassword, IMAPHost: h.addr}
	cold := NewClient(account, config, report.Discard()).(*client)
	if _, err := cold.ConversationCandidates(context.Background(), ids[0]); err == nil {
		t.Error("ConversationCandidates with a failing dial returned nil")
	}
	if _, err := cold.RecentWith(context.Background(), "a@example.com", nil, base, 10); err == nil {
		t.Error("RecentWith with a failing dial returned nil")
	}
	// A cancelled finder call fails as cancelled, before any dial.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := live.ConversationCandidates(ctx, ids[0]); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled ConversationCandidates = %v, want context.Canceled", err)
	}
	if _, err := live.RecentWith(ctx, "a@example.com", nil, base, 10); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled RecentWith = %v, want context.Canceled", err)
	}
}
