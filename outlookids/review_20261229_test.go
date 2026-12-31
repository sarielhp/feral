package outlookids

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/followup"
	"github.com/sarielhp/feral/watcher"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/cache/meta"
)

func TestReviewDec29FutureManifest(t *testing.T) {
	acct := cachedir.At(t.TempDir())
	before := meta.Manifest{Version: meta.CurrentVersion + 1, Backend: "outlook", IDScheme: meta.SchemeGraphDefault}
	if err := meta.Write(acct, before); err != nil {
		t.Fatal(err)
	}
	_, err := Migrate(t.Context(), Options{Account: acct})
	after, _, readErr := meta.Read(acct)
	if err == nil || after != before {
		t.Fatalf("migration err=%v, manifest=%+v, read err=%v", err, after, readErr)
	}
}

func TestReviewDec29Staging(t *testing.T) {
	root := t.TempDir()
	live := cachedir.At(filepath.Join(root, "work"))
	staging := live.Path() + stagingSuffix
	for _, dir := range []string{live.Path(), staging} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	f := filepath.Join(staging, "message")
	if err := os.WriteFile(f, []byte("first run"), 0600); err != nil {
		t.Fatal(err)
	}
	release, err := watcher.HoldWatchLock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	_, err = Migrate(t.Context(), Options{Account: live, CacheRoot: root})
	if _, statErr := os.Stat(f); os.IsNotExist(statErr) {
		t.Fatalf("active staging removed with watch lock held, migrate err=%v", err)
	}
}

func TestReviewDec29UnreadableJournal(t *testing.T) {
	f := newFixture(t)
	must(t, os.Mkdir(filepath.Join(f.live.Path(), "splice_journal.json"), 0700))
	if _, err := Migrate(t.Context(), f.options()); err == nil || f.calls != 0 {
		t.Fatalf("translated with unreadable journal: %d calls, %v", f.calls, err)
	}
}

func TestReviewDec29RetryAfterSwap(t *testing.T) {
	f := newFixture(t)
	opts := f.options()
	translate := opts.Translate
	opts.Translate = func(ctx context.Context, ids []email.ID) (map[email.ID]email.ID, error) {
		mapped, err := translate(ctx, ids)
		must(t, os.WriteFile(followup.Path(f.root), []byte("{"), 0600))
		return mapped, err
	}
	if _, err := Migrate(t.Context(), opts); err == nil || !meta.ImmutableIDs(f.live) {
		t.Fatalf("expected post-swap failure, got %v", err)
	}
	must(t, os.Remove(followup.Path(f.root)))
	must(t, followup.Put(f.root, followup.Entry{Account: "work", ID: "a"}))
	if _, err := Migrate(t.Context(), f.options()); err != nil {
		t.Fatal(err)
	}
	reminders, err := followup.Load(f.root)
	must(t, err)
	seen, err := watcher.SeenIDs(f.root, "work")
	must(t, err)
	if f.calls != 1 || len(reminders.Entries) != 1 || reminders.Entries[0].ID != "A-immutable" || len(seen) != 2 {
		t.Fatalf("recovery: %d calls, reminders %+v, seen %v", f.calls, reminders, seen)
	}
}
