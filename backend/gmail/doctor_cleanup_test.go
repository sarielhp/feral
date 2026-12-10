package gmail

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/report"
	"golang.org/x/oauth2"
)

// doctorCleanupTransport fakes the Gmail endpoints RunRESTTests reaches:
// label create, message insert, modify and delete all succeed, but the
// deferred label delete answers 500.
type doctorCleanupTransport struct{}

func (doctorCleanupTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p := req.URL.Path
	switch {
	case req.Method == http.MethodPost && strings.HasSuffix(p, "/labels"):
		return jsonResponse(req, 200, `{"id":"Label_doc","name":"test/temp/label-x","type":"user"}`), nil
	case req.Method == http.MethodPost && strings.HasSuffix(p, "/messages/m1/modify"):
		return jsonResponse(req, 200, `{"id":"m1","labelIds":["Label_doc"]}`), nil
	case req.Method == http.MethodPost && strings.HasSuffix(p, "/messages"):
		return jsonResponse(req, 200, `{"id":"m1","labelIds":["INBOX"]}`), nil
	case req.Method == http.MethodDelete && strings.HasSuffix(p, "/messages/m1"):
		return jsonResponse(req, http.StatusNoContent, ""), nil
	case req.Method == http.MethodDelete && strings.HasSuffix(p, "/labels/Label_doc"):
		return jsonResponse(req, 500, `{"error":{"code":500,"message":"backendError","errors":[{"domain":"global","reason":"backendError","message":"boom"}]}}`), nil
	default:
		return jsonResponse(req, http.StatusNotFound, `{"error":{"code":404,"message":"not found"}}`), nil
	}
}

// // failures in labelCleanupErr/msgCleanupErr but never reads them, so when
// every explicit step succeeds and the deferred label delete then fails,
// the diagnostic returns nil -- it reports success while leaving its test
// label on the account.
func TestRunRESTTestsReportsCleanupFailure(t *testing.T) {
	dir := t.TempDir()
	creds := `{"installed":{"client_id":"test-client","client_secret":"test-secret","redirect_uris":["http://127.0.0.1"],"auth_uri":"https://accounts.google.com/o/oauth2/auth","token_uri":"https://oauth2.googleapis.com/token"}}`
	if err := os.WriteFile(filepath.Join(dir, "credentials.json"), []byte(creds), 0600); err != nil {
		t.Fatalf("seed credentials: %v", err)
	}
	tok, _ := json.Marshal(&oauth2.Token{AccessToken: "test-access", TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)})
	if err := os.WriteFile(filepath.Join(dir, "token.json"), tok, 0600); err != nil {
		t.Fatalf("seed token: %v", err)
	}

	saved := http.DefaultTransport
	http.DefaultTransport = doctorCleanupTransport{}
	defer func() { http.DefaultTransport = saved }()

	cfg := &Config{
		Credentials: cfg_g.Credentials{Username: "me@example.com"},
		Paths:       cfg_g.Paths{ConfigDir: dir},
	}
	err := RunRESTTests(report.Discard(), cfg)
	if err == nil {
		t.Fatal("RunRESTTests = nil although the deferred label cleanup delete failed; the cleanup failure must be reported")
	}
}
