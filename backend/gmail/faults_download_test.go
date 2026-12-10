package gmail

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	gmailapi "google.golang.org/api/gmail/v1"

	"github.com/sarielhp/feral/backend/backendtest"
	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/report"
)

// downloadOp is one path that downloads message m1 into the account cache.
type downloadOp struct {
	name string
	run  func(context.Context, *Config, *gmailapi.Service) error
}

func downloadOps() []downloadOp {
	ids := []email.ID{"m1"}
	viaClient := func(cfg *Config, srv *gmailapi.Service) *client {
		return &client{config: cfg, rep: report.Discard(), srv: srv}
	}
	return []downloadOp{
		{"client raw", func(ctx context.Context, cfg *Config, srv *gmailapi.Service) error {
			raw, err := viaClient(cfg, srv).GetRawMessageContext(ctx, ids[0])
			if err == nil && string(raw) != faultRawMessage {
				return fmt.Errorf("returned %d bytes that are not the message", len(raw))
			}
			return err
		}},
		{"client prefetch", func(ctx context.Context, cfg *Config, srv *gmailapi.Service) error {
			return viaClient(cfg, srv).PrefetchMessagesContext(ctx, ids)
		}},
		{"folder sync store", func(ctx context.Context, cfg *Config, srv *gmailapi.Service) error {
			return newMessageStore(cfg, srv).PrefetchContext(ctx, ids)
		}},
		{"spam download", func(ctx context.Context, cfg *Config, srv *gmailapi.Service) error {
			return downloadMissingSpamEmailsWithContext(ctx, report.Discard(), srv, cfg, email.IDStrings(ids), "test")
		}},
	}
}

// TestFaults_DownloadNeverCachesAPartialMessage: a download that failed --
// refused, cut off halfway, answered with a web page, reset or stalled past
// its deadline -- reports an error and leaves nothing in the cache, because
// a cached body is never downloaded again and a partial one would stand for
// the message for good. The second download, with the fault spent, must
// cache the whole message: that is what shows the cache was really in use.
func TestFaults_DownloadNeverCachesAPartialMessage(t *testing.T) {
	for _, op := range downloadOps() {
		for _, f := range backendtest.Faults {
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				ft := &backendtest.FaultTransport{Fault: f, Match: onRequest(http.MethodGet, "/messages/m1"), Times: 1}
				srv := faultService(t, ft, time.Minute)
				cfg := &Config{AccountCache: cachedir.At(t.TempDir())}

				ctx, cancel := context.WithTimeout(context.Background(), stallLimit)
				err := promptly(t, func() error { return op.run(ctx, cfg, srv) })
				cancel()
				if err == nil {
					t.Errorf("err = nil after %v, want the failed download reported", f)
				}
				if ok, _ := msg.Exists(cfg.AccountCache, "m1"); ok {
					t.Fatalf("message cached after %v", f)
				}

				ctx, cancel = context.WithTimeout(context.Background(), stallBound)
				defer cancel()
				if retryErr := op.run(ctx, cfg, srv); retryErr != nil {
					t.Fatalf("download with the fault spent: %v", retryErr)
				}
				got, err := msg.Read(cfg.AccountCache, "m1")
				if err != nil || string(got) != faultRawMessage {
					t.Errorf("cached %d bytes (err %v), want the %d-byte message", len(got), err, len(faultRawMessage))
				}
				if ft.Matched() != 2 {
					t.Errorf("%d downloads, want 2", ft.Matched())
				}
			})
		}
	}
}

// listOp is one path that lists message IDs, and the faults it retries.
type listOp struct {
	name    string
	retried map[backendtest.Fault]bool
	run     func(context.Context, *gmailapi.Service) ([]string, error)
}

func listOps() []listOp {
	return []listOp{
		{"folder list", map[backendtest.Fault]bool{backendtest.FaultThrottle: true, backendtest.FaultUnavailable: true},
			func(ctx context.Context, srv *gmailapi.Service) ([]string, error) {
				msgs, err := listFolderMessageIDs(ctx, srv, "INBOX", "INBOX", 0)
				ids := make([]string, 0, len(msgs))
				for _, m := range msgs {
					ids = append(ids, m.Id)
				}
				return ids, err
			}},
		{"search", nil, func(_ context.Context, srv *gmailapi.Service) ([]string, error) {
			ids, err := searchMessageIDs(srv, "from:x", 0)
			return email.IDStrings(ids), err
		}},
		{"latest inbox", nil, func(ctx context.Context, srv *gmailapi.Service) ([]string, error) {
			ids, err := (&client{rep: report.Discard(), srv: srv}).LatestInboxIDs(ctx, 10)
			return email.IDStrings(ids), err
		}},
	}
}

// TestFaults_ListingsAreWholeOrAnError: a listing either fails or returns
// every ID the server listed; a failure that came back as an empty or partial
// list would read as "the folder is empty" and drop the folder index. A
// retried 429 or 503 must end in the whole list.
func TestFaults_ListingsAreWholeOrAnError(t *testing.T) {
	want := []string{"m1", "m2"}
	for _, op := range listOps() {
		for _, f := range backendtest.Faults {
			t.Run(op.name+"/"+f.String(), func(t *testing.T) {
				ft := &backendtest.FaultTransport{Fault: f, Match: onRequest(http.MethodGet, "/messages"), Times: 1}
				srv := faultService(t, ft, stallLimit)
				ctx, cancel := context.WithTimeout(context.Background(), stallLimit)
				defer cancel()
				var got []string
				err := promptly(t, func() (err error) {
					got, err = op.run(ctx, srv)
					return err
				})
				if op.retried[f] {
					if err != nil || !slices.Equal(got, want) || ft.Matched() != 2 {
						t.Errorf("got %v, %v after %d requests; want %v after one retry", got, err, ft.Matched(), want)
					}
					return
				}
				if err == nil || len(got) != 0 {
					t.Errorf("got %v, %v after %v; want an error and no IDs", got, err, f)
				}
			})
		}
	}
}
