package outlook

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/folderindex"
	"github.com/sarielhp/feral/cfg_acc"
	"github.com/sarielhp/feral/cfg_g"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/report"
)

// On a cache keyed by Graph's default IDs a move renames the message:
// Graph answers /move with the moved message's new ID, which MoveEmail
// discards. The caching decorator therefore drops the old ID from the
// source and forgets the destination index instead of listing the whole
// destination folder to learn the new ID on every move; the destination
// lists afresh when next opened.
func TestMoveDefaultID(t *testing.T) {
	folderByID := map[string]string{"f-inbox": "Inbox", "f-archive": "Archive", "f-junk": "Junk Email"}
	server := map[string][]email.ID{"inbox": {"m1"}, "archive": {"keep"}}
	resp := func(code int, body string) *http.Response {
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
	}
	transport := moveDefaultIDTransport(func(req *http.Request) (*http.Response, error) {
		p := req.URL.Path
		switch {
		case strings.HasSuffix(p, "/$value"):
			return resp(200, "Subject: x\r\n\r\nbody\r\n"), nil
		case strings.HasSuffix(p, "/childFolders"):
			return resp(200, `{"value":[]}`), nil
		case req.Method == http.MethodGet && strings.HasSuffix(p, "/mailFolders"):
			return resp(200, `{"value":[{"id":"f-inbox","displayName":"Inbox"},{"id":"f-archive","displayName":"Archive"},{"id":"f-junk","displayName":"Junk Email"}]}`), nil
		case req.Method == http.MethodGet && strings.HasSuffix(p, "/messages"):
			parts := strings.Split(p, "/")
			name := folderByID[parts[len(parts)-2]]
			var sb strings.Builder
			sb.WriteString(`{"value":[`)
			for i, id := range server[strings.ToLower(name)] {
				if i > 0 {
					sb.WriteString(",")
				}
				sb.WriteString(`{"id":"` + string(id) + `","isRead":false}`)
			}
			return resp(200, sb.String()+`]}`), nil
		case req.Method == http.MethodPost && strings.HasSuffix(p, "/move"):
			seg := p[strings.LastIndex(p, "/messages/")+len("/messages/"):]
			id, _, _ := strings.Cut(seg, "/")
			id, _ = url.PathUnescape(id)
			var payload struct {
				DestinationID string `json:"destinationId"`
			}
			b, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(b, &payload)
			for k := range server {
				server[k] = slices.DeleteFunc(server[k], func(x email.ID) bool { return x == email.ID(id) })
			}
			newID := "new-" + id
			dest := strings.ToLower(folderByID[payload.DestinationID])
			server[dest] = append(server[dest], email.ID(newID))
			return resp(201, `{"id":"`+newID+`"}`), nil
		}
		return resp(404, `{"error":{"code":"NotFound"}}`), nil
	})

	acct := cachedir.At(t.TempDir())
	c := &client{
		config:          &cfg_g.Config{AccountCache: acct, Policy: cfg_g.Policy{Limit: 100}},
		account:         cfg_acc.AccountConfig{Name: "test", Type: "outlook", SpamFolder: "Junk Email"},
		client:          &http.Client{Transport: transport},
		rep:             report.Discard(),
		idsChangeOnMove: true, // a legacy cache keyed by default IDs
	}
	if err := folderindex.ReplaceAll(acct, "Inbox", []email.ID{"m1"}); err != nil {
		t.Fatal(err)
	}
	if err := folderindex.ReplaceAll(acct, "Archive", []email.ID{"keep"}); err != nil {
		t.Fatal(err)
	}

	checking := mailclient.NewCheckingMailClient(c, "test", &cache.DiskCacheStore{Dir: acct})
	if err := checking.MoveEmail([]email.ID{"m1"}, label.FromServer("Inbox"), label.FromServer("Archive")); err != nil {
		t.Fatalf("MoveEmail: %v", err)
	}
	if ids, err := folderindex.IDs(acct, "Inbox"); err != nil || len(ids) != 0 {
		t.Errorf("Inbox index = %v, %v; want empty (the server holds m1 nowhere in Inbox)", ids, err)
	}
	if ids, err := folderindex.IDs(acct, "Archive"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Archive index = %v, %v; want forgotten (no index, so it lists afresh when next opened)", ids, err)
	}
	for _, folder := range []string{"Inbox", "Archive", "Junk Email"} {
		if ids, err := folderindex.IDs(acct, folder); err == nil && slices.Contains(ids, email.ID("m1")) {
			t.Errorf("%s index = %v; want the old ID m1 nowhere", folder, ids)
		}
	}
}

type moveDefaultIDTransport func(*http.Request) (*http.Response, error)

func (f moveDefaultIDTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
