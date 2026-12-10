package gmail

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
	"golang.org/x/oauth2"
	"google.golang.org/api/googleapi"
)

// uploadListErrTransport answers the first label list (the ensure step)
// with the Clients label, fails every later label list with a 500, and
// records whether an insert was ever attempted.
type uploadListErrTransport struct {
	lists    int
	inserted bool
}

func (bt *uploadListErrTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p := req.URL.Path
	switch {
	case req.Method == http.MethodGet && strings.HasSuffix(p, "/labels"):
		bt.lists++
		if bt.lists == 1 {
			return jsonResponse(req, 200, `{"labels":[{"id":"Label_1","name":"Clients","type":"user"}]}`), nil
		}
		return jsonResponse(req, 500, `{"error":{"code":500,"message":"backendError","errors":[{"domain":"global","reason":"backendError","message":"boom"}]}}`), nil
	case req.Method == http.MethodPost && strings.HasSuffix(p, "/messages"):
		bt.inserted = true
		return jsonResponse(req, 200, `{"id":"m1","labelIds":["Label_1"]}`), nil
	default:
		return jsonResponse(req, http.StatusNotFound, `{"error":{"code":404,"message":"not found"}}`), nil
	}
}

// // after ensuring it, but swallows that list's error (`if err == nil`).
// A failed list is then reported as "target label not found", a different
// failure from the one that happened, sending the user to fix a label
// that exists.
func TestUploadRawEmailReturnsListError(t *testing.T) {
	dir := t.TempDir()
	creds := `{"installed":{"client_id":"test-client","client_secret":"test-secret","redirect_uris":["http://127.0.0.1"],"auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token"}}`
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(creds), 0600); err != nil {
		t.Fatalf("seed credentials: %v", err)
	}
	tok, _ := json.Marshal(&oauth2.Token{AccessToken: "test-access", TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)})
	if err := os.WriteFile(filepath.Join(dir, "token.json"), tok, 0600); err != nil {
		t.Fatalf("seed token: %v", err)
	}

	bt := &uploadListErrTransport{}
	saved := http.DefaultTransport
	http.DefaultTransport = bt
	defer func() { http.DefaultTransport = saved }()

	cfg := &Config{
		Credentials: cfg_g.Credentials{Username: "me@example.com"},
		Paths:       cfg_g.Paths{ConfigDir: dir},
	}
	c := NewClient(AccountConfig{}, cfg, report.Discard())
	id, err := c.UploadRawEmail([]byte("From: a@example.com\r\n\r\nbody\r\n"), label.FromServer("Clients"))
	if err == nil {
		// Acceptable only if the upload genuinely happened without the
		// second list (e.g. the ensure step returned the ID).
		if !bt.inserted || id != "m1" {
			t.Fatalf("UploadRawEmail = (%q, nil) but inserted=%v; success without an upload invents the result", id, bt.inserted)
		}
		return
	}
	if strings.Contains(err.Error(), "not found") {
		t.Fatalf("err = %v; a failed label list was misreported as the label not existing", err)
	}
	var gErr *googleapi.Error
	if !errors.As(err, &gErr) || gErr.Code != 500 {
		t.Fatalf("err = %v; want the label-list 500 surfaced (wrapped), not a different failure", err)
	}
}
