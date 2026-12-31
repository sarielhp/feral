package transfer

import (
	"errors"
	"slices"
	"testing"

	"github.com/sarielhp/feral/cache"
	"github.com/sarielhp/feral/cache/msg"
	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/label"
)

// A message keeps its marks when it changes account: an upload arrives read,
// so new mail moved to another account was never seen as new there.
func TestMoveCarriesUnreadAndStar(t *testing.T) {
	for name, tc := range map[string]struct {
		read, flagged, file bool
		refuse              error
		unread, starred     int
	}{
		"unread and starred":     {flagged: true, unread: 1, starred: 1},
		"read":                   {read: true},
		"from a file":            {flagged: true, file: true},
		"the mark cannot be set": {refuse: errors.New("no")},
	} {
		t.Run(name, func(t *testing.T) {
			src, dst := moverAccounts(t, nil)
			src.BackendTypeVal = "jmap"
			src.CapabilitiesVal.RemoveByDelete = tc.file
			if tc.refuse != nil {
				dst.FailOn = map[string]error{"MarkAsUnread": tc.refuse}
			}
			acct := src.Cfg.AccountCache
			it := sampleItem(t, acct)
			if err := msg.SetFlagged(acct, it.ID, tc.flagged); err != nil {
				t.Fatal(err)
			}
			if tc.read {
				if err := cache.MarkIDsRead(acct, []email.ID{it.ID}, nil); err != nil {
					t.Fatal(err)
				}
			}
			var calls []removal
			m, err := NewMover(src, dst, label.FromServer("INBOX"), Options{Remove: recordingRemover(&calls, nil)})
			if err != nil {
				t.Fatal(err)
			}
			res := m.Move(it)
			if !res.OK() || len(calls) != 1 {
				t.Fatalf("Move = %+v with %d removals; a mark must not stop it", res, len(calls))
			}
			if len(dst.MarkedUnread) != tc.unread || len(dst.FlaggedIDs) != tc.starred || slices.Contains(dst.MarkedUnread, it.ID) {
				t.Errorf("marked unread %v and starred %v, want %d and %d, by the new ID", dst.MarkedUnread, dst.FlaggedIDs, tc.unread, tc.starred)
			}
		})
	}
}
