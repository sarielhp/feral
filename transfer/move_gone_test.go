package transfer

import (
	"fmt"
	"testing"

	"github.com/sarielhp/feral/label"
	"github.com/sarielhp/feral/mailclient"
)

// A removal that reports mailclient.ErrMessageGone is already done: the
// message is confirmed on the destination and no longer exists on the source.
// Move must take it as done (as Recover does, and as ErrMessageGone's doc
// prescribes for a caller only finishing a removal), not report StageRemove
// failure and leave the removal owed in the journal.
func TestMoverMoveTreatsGoneSourceAsRemoved(t *testing.T) {
	src, dst := moverAccounts(t, nil)
	gone := fmt.Errorf("move to trash: %w", mailclient.ErrMessageGone)
	var calls []removal
	m, err := NewMover(src, dst, label.FromServer("INBOX"), Options{Remove: recordingRemover(&calls, gone)})
	if err != nil {
		t.Fatal(err)
	}
	res := m.Move(sampleItem(t, src.Cfg.AccountCache))
	if !res.OK() {
		t.Fatalf("Move = %+v (err %v); want success: the source message is gone, which is the removal's goal", res, res.Err)
	}
	j, err := OpenJournal(src.Cfg.AccountCache)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(j.Pending()); n != 0 {
		t.Errorf("%d journal entries still owed after a gone source was reported done; want none", n)
	}
}
