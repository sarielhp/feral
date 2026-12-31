package imap

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
)

const (
	testUsername = "feral-user"
	testPassword = "feral-pass"
)

// memHarness is a local in-memory IMAP server on 127.0.0.1 reached
// through the plaintext dial seam. No test in this package touches a
// network beyond loopback, and every cache lives in a t.TempDir.
type memHarness struct {
	user *imapmemserver.User
	addr string
	// marked are system folders beyond the user's, by special-use mark.
	marked map[string]goimap.MailboxAttr
}

// markingSession lists the harness's marked folders too, with their marks only
// where the client asked for them, as RFC 6154 lets a server do. The memory
// server itself keeps no marks.
type markingSession struct {
	imapserver.SessionIMAP4rev2
	h *memHarness
}

func (s markingSession) List(w *imapserver.ListWriter, ref string, patterns []string, options *goimap.ListOptions) error {
	for name, mark := range s.h.marked {
		data := &goimap.ListData{Mailbox: name, Delim: '/'}
		if options.ReturnSpecialUse {
			data.Attrs = []goimap.MailboxAttr{mark}
		}
		if err := w.WriteList(data); err != nil {
			return err
		}
	}
	return s.SessionIMAP4rev2.List(w, ref, patterns, options)
}

// sizedLiteral adapts a strings.Reader to go-imap's LiteralReader, the
// shape User.Append wants for seeding a mailbox directly.
type sizedLiteral struct {
	r *strings.Reader
}

func (l sizedLiteral) Read(p []byte) (int, error) { return l.r.Read(p) }

func (l sizedLiteral) Size() int64 { return l.r.Size() }

// startMemServer starts the in-memory server with one INBOX and points
// the package dial seam at plaintext loopback for the test's duration.
func startMemServer(t *testing.T) *memHarness {
	t.Helper()
	usePlaintextDial(t)

	user := imapmemserver.NewUser(testUsername, testPassword)
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatalf("create INBOX: %v", err)
	}
	mem := imapmemserver.New()
	mem.AddUser(user)

	h := &memHarness{user: user}
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return markingSession{mem.NewSession().(imapserver.SessionIMAP4rev2), h}, nil, nil
		},
		Caps:         imapCapSet(),
		InsecureAuth: true,
	})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()
	})
	h.addr = listener.Addr().String()
	return h
}

func imapCapSet() goimap.CapSet {
	return goimap.CapSet{goimap.CapIMAP4rev1: {}, goimap.CapIMAP4rev2: {}, goimap.CapSpecialUse: {}, goimap.CapListExtended: {}}
}

// usePlaintextDial replaces the package dial seam with plaintext
// loopback dialling and restores the production seam afterwards.
func usePlaintextDial(t *testing.T) {
	t.Helper()
	original := dial
	dial = func(ctx context.Context, addr string) (*imapclient.Client, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return imapclient.DialInsecure(addr, &imapclient.Options{Dialer: &net.Dialer{Timeout: 10 * time.Second}})
	}
	t.Cleanup(func() { dial = original })
}

// createFolder adds a mailbox to the server's user.
func (h *memHarness) createFolder(t *testing.T, name string) {
	t.Helper()
	if err := h.user.Create(name, nil); err != nil {
		t.Fatalf("create folder %q: %v", name, err)
	}
}

// appendMessage seeds one message with the given internal date (the
// server's arrival time) and flags, returning the server's answer.
func (h *memHarness) appendMessage(t *testing.T, mailbox, raw string, rcvd time.Time, flags ...goimap.Flag) *goimap.AppendData {
	t.Helper()
	data, err := h.user.Append(mailbox, sizedLiteral{r: strings.NewReader(raw)}, &goimap.AppendOptions{Time: rcvd, Flags: flags})
	if err != nil {
		t.Fatalf("append to %q: %v", mailbox, err)
	}
	return data
}

// rawMessage builds one ordinary message. The Date header is fixed and
// deliberately unrelated to any internal date a test appends the
// message with, so a backend reading the header for arrival order or
// age fails loudly.
func rawMessage(subject, from string) string {
	return "From: " + from + "\r\n" +
		"To: reader@example.com\r\n" +
		"Subject: " + subject + "\r\n" +
		"Message-ID: <" + strings.ReplaceAll(subject, " ", "-") + "@example.com>\r\n" +
		"Date: Thu, 01 Jan 2030 00:00:00 +0000\r\n" +
		"Content-Type: text/plain; charset=utf-8\r\n" +
		"\r\n" +
		"Body of " + subject + ", with a zebra word.\r\n"
}

// newTestClient builds a backend client against the harness server
// with its cache in a fresh temporary directory.
func (h *memHarness) newTestClient(t *testing.T) *client {
	t.Helper()
	return h.newClientWithLimit(t, 100)
}

func (h *memHarness) newClientWithLimit(t *testing.T, limit int) *client {
	t.Helper()
	config := &cfg_g.Config{
		AccountCache: cachedir.At(t.TempDir()),
		Policy:       cfg_g.Policy{Limit: limit},
	}
	account := cfg_acc.AccountConfig{
		Name: "test", Type: "imap",
		Username: testUsername, Password: testPassword, IMAPHost: h.addr,
	}
	return NewClient(account, config, report.Discard()).(*client)
}
