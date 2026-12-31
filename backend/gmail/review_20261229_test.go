package gmail

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
	gmailapi "google.golang.org/api/gmail/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"

	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/report"
)

type reviewFilterTransport struct {
	attempted bool
	inserts   int
	repair    bool
}

func (f *reviewFilterTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch {
	case strings.HasSuffix(req.URL.Path, "/labels"):
		return jsonResponse(req, 200, `{"labels":[{"id":"Label_1","name":"Clients","type":"user"}]}`), nil
	case strings.HasSuffix(req.URL.Path, "/messages"):
		f.inserts++
		return jsonResponse(req, 200, `{"id":"m1","labelIds":["TRASH"]}`), nil
	case strings.HasSuffix(req.URL.Path, "/messages/m1"):
		return jsonResponse(req, 200, `{"id":"m1","labelIds":["TRASH"]}`), nil
	case strings.HasSuffix(req.URL.Path, "/modify"):
		f.attempted = true
		if f.repair {
			return jsonResponse(req, 200, `{"id":"m1","labelIds":["Label_1"]}`), nil
		}
	}
	return jsonResponse(req, 403, `{"error":{"code":403,"message":"refused"}}`), nil
}

func TestReviewDec29FilterCorrection(t *testing.T) {
	dir := t.TempDir()
	tr := &reviewFilterTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = old })
	files := map[string]string{
		"credentials.json": `{"installed":{"client_id":"test","client_secret":"fake","redirect_uris":["http://127.0.0.1"],"auth_uri":"https://example.org","token_uri":"https://example.org"}}`,
		"token.json":       `{"access_token":"fixture","token_type":"Bearer"}`,
	}
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &Config{AccountCache: cachedir.At(t.TempDir()), Paths: cfg_g.Paths{ConfigDir: dir}}
	client := NewClient(AccountConfig{}, cfg, report.Discard())
	id, err := client.UploadRawEmail([]byte("From: a@example.org\r\n\r\ntext"), label.FromServer("Clients"))
	if !tr.attempted {
		t.Fatalf("did not reach caller's correction step, err=%v", err)
	}
	if id != "m1" || err == nil {
		t.Fatalf("expected retained remote ID and filing error, got %s, %v", id, err)
	}
	tr.repair = true
	retry := NewClient(AccountConfig{}, cfg, report.Discard())
	id, err = retry.UploadRawEmail([]byte("From: a@example.org\r\n\r\ntext"), label.FromServer("Clients"))
	if id != "m1" || err != nil || tr.inserts != 1 {
		t.Fatalf("repair = %s, %v, inserts = %d", id, err, tr.inserts)
	}
}

func TestReviewDec29TokenOwner(t *testing.T) {
	d := t.TempDir()
	path := filepath.Join(d, TokenFileNames("corp_com")[0])
	if err := os.WriteFile(path, []byte("marker"), 0600); err != nil {
		t.Fatal(err)
	}
	got := GetTokenPath(&Config{Paths: cfg_g.Paths{ConfigDir: d}, SelectedAccount: "corp.com", Accounts: []AccountConfig{{Name: "corp.com"}, {Name: "corp_com"}}})
	if b, err := os.ReadFile(got); err == nil && string(b) == "marker" {
		t.Fatalf("%s taken from %s", filepath.Base(got), filepath.Base(path))
	}
}

type reviewLabelTransport struct{ modified string }

func (f *reviewLabelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	switch {
	case strings.HasSuffix(req.URL.Path, "/labels"):
		return jsonResponse(req, 200, `{"labels":[{"id":"Label_1","name":"Clients","type":"user"},{"id":"TRASH","name":"TRASH","type":"system"}]}`), nil
	case strings.HasSuffix(req.URL.Path, "/messages"):
		return jsonResponse(req, 200, `{"messages":[{"id":"m1"}]}`), nil
	case strings.HasSuffix(req.URL.Path, "/batchModify"):
		b, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		f.modified = string(b)
	}
	return jsonResponse(req, 403, `{"error":{"code":403,"message":"test stops at mutation"}}`), nil
}
func TestReviewDec29SystemMerge(t *testing.T) {
	dir := t.TempDir()
	tr := &reviewLabelTransport{}
	old := http.DefaultTransport
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = old })
	for name, b := range map[string]string{
		"credentials.json": `{"installed":{"client_id":"test","client_secret":"fake","redirect_uris":["http://127.0.0.1"],"auth_uri":"https://example.org","token_uri":"https://example.org"}}`,
		"token.json":       `{"access_token":"fixture","token_type":"Bearer"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	err := renameGmailLabelREST(report.Discard(), &Config{Paths: cfg_g.Paths{ConfigDir: dir}}, "Clients", "Trash")
	if err == nil || tr.modified != "" {
		t.Fatalf("rename submitted %s, err=%v", tr.modified, err)
	}
}

func TestReviewDec29PreviewToken(t *testing.T) {
	dir := t.TempDir()
	cfg := &Config{Paths: cfg_g.Paths{ConfigDir: dir}, ReadOnly: true, DryRun: true}
	path := GetTokenPath(cfg)
	if err := os.WriteFile(path, []byte("marker"), 0600); err != nil {
		t.Fatal(err)
	}
	err := HandleScopeError(report.Discard(), cfg, &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: "forbidden"}}})
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		t.Fatalf("dry-run removed token after generic refusal: %v", err)
	}
}

func TestReviewDec29RuleEquivalence(t *testing.T) {
	r := rule{Sender: "sender@example.org"}
	other := buildRuleFilter(r, "Label_1")
	other.Criteria.Subject = "only these messages"
	if findExistingRuleFilter([]*gmailapi.Filter{other}, r) != nil {
		t.Fatal("narrower rule treated as equivalent")
	}
	other.Criteria.Subject = ""
	other.Criteria.Query = "is:starred"
	if findExistingRuleFilter([]*gmailapi.Filter{other}, r) != nil {
		t.Fatal("overlooked a separate query criterion")
	}
	other.Action.RemoveLabelIds = nil
	if filterHasLabel(other.Action, "Label_1") {
		t.Fatal("overlooked missing archive action")
	}
}

type spamPages struct{}

func (spamPages) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Query().Get("pageToken") == "next" {
		return jsonResponse(req, 200, `{"messages":[{"id":"b"}]}`), nil
	}
	return jsonResponse(req, 200, `{"messages":[{"id":"a"}],"nextPageToken":"next"}`), nil
}

func TestReviewDec29TrainingPages(t *testing.T) {
	c := &client{config: &Config{AccountCache: cachedir.At(t.TempDir())}}
	srv, err := gmailapi.NewService(t.Context(), option.WithHTTPClient(&http.Client{Transport: spamPages{}}))
	if err != nil {
		t.Fatal(err)
	}
	ids, missing, err := fetchSpamIDsToTrain(report.Discard(), srv, 1, c.config.AccountCache)
	if err != nil || !slices.Equal(ids, []email.ID{"a", "b"}) || len(missing) != 2 {
		t.Fatalf("IDs %v missing %v err %v", ids, missing, err)
	}
	if err := c.FinishTraining(ids, map[string]bool{"b": true}, 0); err == nil || !slices.Equal(c.TrainedSpamIDs(), []email.ID{"b"}) {
		t.Fatalf("failed training was ignored: %v, %v", err, c.TrainedSpamIDs())
	}
}
