package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/mailclient"
)

// Message HTML reaches a browser only through email.ForBrowser (AGENTS.md).
// openAttachmentFile rewrites the temp file in place and discards the
// error (`_ = os.WriteFile(...)`); when the read or the rewrite fails it
// still launches the browser on the sender's raw HTML -- scripts run and
// remote images load, exactly what ForBrowser exists to prevent. A failed
// rewrite must fail closed: no browser, or a browser given only rewritten
// content.
func TestOpenAttachmentFile_HtmlRewriteFailureDoesNotLaunch(t *testing.T) {
	opened := make(chan string, 1)
	prev := openBrowserFile
	openBrowserFile = func(path, _ string) error {
		select {
		case opened <- path:
		default:
		}
		return nil
	}
	t.Cleanup(func() { openBrowserFile = prev })

	dir := t.TempDir()
	path := filepath.Join(dir, "page.html")
	// A read-only temp file: the read succeeds but the in-place rewrite
	// fails, so the file the browser would open still holds the sender's
	// raw HTML.
	if err := os.WriteFile(path, []byte("<html><head><script>alert(1)</script></head><body><img src=\"https://tracker.example/pixel\"></body></html>"), 0o400); err != nil {
		t.Fatal(err)
	}
	raw := "<html><head><script>alert(1)</script></head><body><img src=\"https://tracker.example/pixel\"></body></html>"
	cfg := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: dir}, AccountCache: cachedir.At(dir),
		Prefs: cfg_g.Prefs{Browser: "my-browser"}}
	cfg.SelectedAccount = "finder"
	m := newTuiModel(&mailclient.MockMailClient{Cfg: cfg}, "INBOX", nil)
	att := email.Attachment{Filename: "page.html", ContentType: "text/html", Data: []byte(raw)}
	if err := m.openAttachmentFile(att, path); err == nil {
		t.Fatal("expected rewrite error on read-only HTML attachment")
	}

	select {
	case openedPath := <-opened:
		data, err := os.ReadFile(openedPath)
		if err != nil {
			t.Fatalf("browser was handed %q but it cannot be read as the rewritten page: %v", openedPath, err)
		}
		if !strings.Contains(string(data), "Content-Security-Policy") {
			t.Errorf("browser was handed unrewritten sender HTML (no email.ForBrowser policy): %q", data)
		}
	case <-time.After(50 * time.Millisecond):
		// No browser launch: failing closed is the correct behaviour.
	}
}
