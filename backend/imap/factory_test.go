package imap_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/sarielhp/feral/cache/meta"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/mailops"
	"github.com/sarielhp/feral/report"
)

// TestFactoryStackOverTLS drives the production dial seam -- implicit
// TLS, no test replacement -- through mailops.NewMailClient, the full
// decorator stack. The checks internal tests cannot make live here:
// they replace the seam with plaintext, and a test in this package
// cannot import mailops (it imports this package). So this server is
// TLS-only, with a self-signed certificate for 127.0.0.1 that the test
// publishes through SSL_CERT_FILE, which Go's system-roots loader
// honours on Unix. Nothing leaves loopback.
func TestFactoryStackOverTLS(t *testing.T) {
	certFile, serverCert := writeLoopbackCert(t)
	t.Setenv("SSL_CERT_FILE", certFile)

	user := imapmemserver.NewUser("feral-user", "feral-pass")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	raw := "From: factory@example.com\r\nTo: reader@example.com\r\nSubject: via the factory\r\nMessage-ID: <factory@example.com>\r\nDate: Mon, 2 Mar 2026 10:00:00 +0000\r\n\r\nFactory body.\r\n"
	if _, err := user.Append("INBOX", sizedReader{r: strings.NewReader(raw)}, &goimap.AppendOptions{Time: time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	mem := imapmemserver.New()
	mem.AddUser(user)
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{serverCert}, MinVersion: tls.VersionTLS12}
	server := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:      goimap.CapSet{goimap.CapIMAP4rev1: {}, goimap.CapIMAP4rev2: {}},
		TLSConfig: tlsConfig,
	})
	listener, err := tls.Listen("tcp", "127.0.0.1:0", tlsConfig)
	if err != nil {
		t.Fatalf("tls listen: %v", err)
	}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		_ = listener.Close()
	})

	account := cfg_acc.AccountConfig{
		Name: "factory", Type: "imap", ReadOnly: false,
		Username: "feral-user", Password: "feral-pass", IMAPHost: listener.Addr().String(),
	}
	config := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir()}, Policy: cfg_g.Policy{Limit: 10}}
	client, err := mailops.NewMailClient(account, config, report.Discard())
	if err != nil {
		t.Fatalf("NewMailClient: %v", err)
	}
	if !mailclient.Refuses(client) {
		t.Error("the factory stack does not refuse server changes for an imap account with read_only=false")
	}
	if caps := client.Capabilities(); !caps.IDsChangeOnMove {
		t.Errorf("Capabilities().IDsChangeOnMove = false through the factory stack, want true")
	}

	ids, err := client.FetchAndDownloadEmails(label.FromServer("INBOX"), "")
	if err != nil {
		t.Fatalf("FetchAndDownloadEmails over TLS: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("sync returned %d ids, want 1", len(ids))
	}
	summary, err := client.GetMessageSummary(ids[0])
	if err != nil {
		t.Fatalf("GetMessageSummary: %v", err)
	}
	if summary.Subject != "via the factory" {
		t.Errorf("Subject = %q, want via the factory", summary.Subject)
	}
	body, err := client.GetRawMessage(ids[0])
	if err != nil {
		t.Fatalf("GetRawMessage: %v", err)
	}
	if !strings.Contains(string(body), "Factory body.") {
		t.Errorf("body = %q, want the seeded message", body)
	}
	if _, uploadErr := client.UploadRawEmail(body, label.FromServer("INBOX")); !errors.Is(uploadErr, mailclient.ErrReadOnlyOperationBlocked) {
		t.Errorf("UploadRawEmail through the factory stack = %v, want ErrReadOnlyOperationBlocked", uploadErr)
	}

	m, ok, err := meta.Read(config.AccountCacheFor(account))
	if err != nil || !ok {
		t.Fatalf("cache manifest: ok=%v err=%v", ok, err)
	}
	if m.Backend != "imap" || m.IDScheme != meta.SchemeIMAPUID {
		t.Errorf("manifest = %+v, want backend imap scheme %s", m, meta.SchemeIMAPUID)
	}
}

// sizedReader adapts a strings.Reader to go-imap's LiteralReader for
// seeding the in-memory server directly.
type sizedReader struct {
	r *strings.Reader
}

func (s sizedReader) Read(p []byte) (int, error) { return s.r.Read(p) }

func (s sizedReader) Size() int64 { return s.r.Size() }

// writeLoopbackCert mints a self-signed certificate for 127.0.0.1,
// writes the certificate PEM to a temporary file (for SSL_CERT_FILE),
// and returns it with the server's key pair.
// loopbackCertPEM is made once per process: Go loads the system roots
// (SSL_CERT_FILE) once, so a second test run that made a fresh
// certificate would be refused against the first one, cached.
var loopbackCertPEM = sync.OnceValues(func() ([2][]byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return [2][]byte{}, err
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return [2][]byte{}, err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return [2][]byte{}, err
	}
	return [2][]byte{
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	}, nil
})

func writeLoopbackCert(t *testing.T) (string, tls.Certificate) {
	t.Helper()
	pems, err := loopbackCertPEM()
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(pems[0], pems[1])
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(t.TempDir(), "loopback-cert.pem")
	if err := os.WriteFile(certFile, pems[0], 0o600); err != nil {
		t.Fatal(err)
	}
	return certFile, pair
}
