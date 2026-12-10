package msg

import (
	"strings"
	"testing"
	"time"

	"github.com/sarielhp/feral/cache/cachedir"
	"github.com/sarielhp/feral/email"
)

func flaggedInfo(t *testing.T, dir string, id email.ID) bool {
	t.Helper()
	info, err := GetInfo(cachedir.At(dir), id)
	if err != nil {
		return false
	}
	return info.Flagged
}

// The flag lives in the index beside the spam override: CachedEmail
// overlays it whichever way the summary was produced, a cached
// summary on disk is patched to carry it, and storing the body again
// does not lose it.
func TestSetFlaggedRoundTrip(t *testing.T) {
	dir, id := seed(t, withThreadHeaders, time.Now())
	if _, err := CachedEmail(cachedir.At(dir), id); err != nil {
		t.Fatalf("warm summary: %v", err)
	}
	if flaggedInfo(t, dir, id) {
		t.Fatal("a fresh message reads flagged")
	}
	if err := SetFlagged(cachedir.At(dir), id, true); err != nil {
		t.Fatalf("SetFlagged: %v", err)
	}
	if !flaggedInfo(t, dir, id) {
		t.Error("the index does not record the flag")
	}
	em, err := CachedEmail(cachedir.At(dir), id)
	if err != nil || !em.Flagged {
		t.Errorf("CachedEmail flagged = %v (%v), want true", em.Flagged, err)
	}
	summary, err := ReadParsedSummary(cachedir.At(dir), id)
	if err != nil || !strings.Contains(string(summary), `"Flagged":true`) {
		t.Errorf("cached summary = %s (%v), want Flagged:true", summary, err)
	}
	if err := Store(cachedir.At(dir), id, []byte(withThreadHeaders), time.Now()); err != nil {
		t.Fatalf("re-store: %v", err)
	}
	if !flaggedInfo(t, dir, id) {
		t.Error("storing the body again dropped the flag")
	}
	if err := SetFlagged(cachedir.At(dir), id, false); err != nil {
		t.Fatalf("unflag: %v", err)
	}
	if flaggedInfo(t, dir, id) {
		t.Error("unflagging left the index bit set")
	}
	summary, _ = ReadParsedSummary(cachedir.At(dir), id)
	if summary != nil && strings.Contains(string(summary), `"Flagged":true`) {
		t.Errorf("summary still flagged after unflagging: %s", summary)
	}
}

// A batch sync writes a record only for a flagged message it has
// never seen: an unflagged stranger needs none to read as unflagged.
func TestSetFlaggedBatchUnknownIDs(t *testing.T) {
	dir := t.TempDir()
	acct := cachedir.At(dir)
	err := SetFlaggedBatch(acct, map[email.ID]bool{"ghost-flagged": true, "ghost-plain": false})
	if err != nil {
		t.Fatalf("SetFlaggedBatch: %v", err)
	}
	if !flaggedInfo(t, dir, "ghost-flagged") {
		t.Error("a flagged unknown ID got no index record")
	}
	if _, err := GetInfo(acct, "ghost-plain"); err == nil {
		t.Error("an unflagged unknown ID got an index record")
	}
}

// FlaggedIDs lists exactly the flagged index records, sorted, for the
// Flagged view and its tree count: an unflagged record and an unflagged
// stranger (no record at all) are both absent.
func TestFlaggedIDsListsOnlyFlagged(t *testing.T) {
	dir, id := seed(t, withThreadHeaders, time.Now())
	acct := cachedir.At(dir)
	if got := FlaggedIDs(acct); len(got) != 0 {
		t.Fatalf("fresh cache flagged = %v, want none", got)
	}
	if err := SetFlaggedBatch(acct, map[email.ID]bool{id: true, "zz-ghost": true, "aa-plain": false}); err != nil {
		t.Fatalf("SetFlaggedBatch: %v", err)
	}
	want := []email.ID{id, "zz-ghost"}
	got := FlaggedIDs(acct)
	if len(got) != len(want) {
		t.Fatalf("FlaggedIDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("FlaggedIDs[%d] = %q, want %q (all: %v)", i, got[i], want[i], got)
		}
	}
	if err := SetFlagged(acct, id, false); err != nil {
		t.Fatalf("unflag: %v", err)
	}
	if got := FlaggedIDs(acct); len(got) != 1 || got[0] != "zz-ghost" {
		t.Errorf("after unflagging one: %v, want only zz-ghost", got)
	}
}

// A summary written before Flagged existed has no such key; patching
// it adds that key alone, so the older probes still read it as stale
// in the ways they did before.
func TestSetFlaggedPatchesStaleSummary(t *testing.T) {
	dir, id := seed(t, withThreadHeaders, time.Now())
	stale := []byte(`{"ID":"seeded1","Subject":"Re: quarterly report"}`)
	if err := StoreParsedSummary(cachedir.At(dir), id, stale); err != nil {
		t.Fatalf("seed stale summary: %v", err)
	}
	if err := SetFlagged(cachedir.At(dir), id, true); err != nil {
		t.Fatalf("SetFlagged: %v", err)
	}
	stored, err := ReadParsedSummary(cachedir.At(dir), id)
	if err != nil {
		t.Fatalf("read summary: %v", err)
	}
	if !strings.Contains(string(stored), `"Flagged":true`) {
		t.Errorf("patched summary = %s, want Flagged:true added", stored)
	}
	if !strings.Contains(string(stored), `"Subject":"Re: quarterly report"`) {
		t.Errorf("patched summary lost its subject: %s", stored)
	}
}
