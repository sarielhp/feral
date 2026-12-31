package spamlearn

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sarielhp/feral/email"
	"github.com/sarielhp/feral/train"
)

func TestSnapshotFinishTrainingRetainsOnlyTrained(t *testing.T) {
	var snap Snapshot
	ids := []email.ID{"a", "b", "c"}
	if err := snap.FinishTraining(ids, map[string]bool{"a": true, "b": false, "c": true}, 1); err != nil {
		t.Fatalf("FinishTraining with skipped accounting for the rest: %v", err)
	}
	got := snap.TrainedSpamIDs()
	if len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Fatalf("TrainedSpamIDs() = %v, want [a c]", got)
	}
}

func TestSnapshotFinishTrainingCountsSkipped(t *testing.T) {
	var snap Snapshot
	ids := []email.ID{"a", "b", "c"}
	if err := snap.FinishTraining(ids, map[string]bool{"a": true, "c": true}, 1); err != nil {
		t.Fatalf("FinishTraining with skipped accounted for: %v", err)
	}
	got := snap.TrainedSpamIDs()
	if len(got) != 2 || got[0] != "a" || got[1] != "c" {
		t.Fatalf("TrainedSpamIDs() = %v, want [a c]", got)
	}

	err := snap.FinishTraining([]email.ID{"x", "y", "z"}, map[string]bool{"x": true}, 0)
	if err == nil {
		t.Fatal("FinishTraining with two failed messages returned nil error")
	}
	if !strings.Contains(err.Error(), "2") {
		t.Fatalf("error %q does not name the failed count 2", err)
	}
}

func TestSnapshotTrainedSpamIDsReturnsCopy(t *testing.T) {
	var snap Snapshot
	if err := snap.FinishTraining([]email.ID{"a", "b"}, map[string]bool{"a": true, "b": true}, 0); err != nil {
		t.Fatalf("FinishTraining: %v", err)
	}
	first := snap.TrainedSpamIDs()
	first[0] = "mutated"
	second := snap.TrainedSpamIDs()
	if len(second) != 2 || second[0] != "a" || second[1] != "b" {
		t.Fatalf("returned slice was not private: got %v", second)
	}
}

func TestSnapshotResetTraining(t *testing.T) {
	var snap Snapshot
	if err := snap.FinishTraining([]email.ID{"a"}, map[string]bool{"a": true}, 0); err != nil {
		t.Fatalf("FinishTraining: %v", err)
	}
	snap.ResetTraining()
	if got := snap.TrainedSpamIDs(); len(got) != 0 {
		t.Fatalf("TrainedSpamIDs() after reset = %v, want empty", got)
	}
}

func TestSnapshotConcurrentUse(_ *testing.T) {
	var snap Snapshot
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			_ = snap.FinishTraining([]email.ID{"a", "b"}, map[string]bool{"a": true}, 0)
		}()
		go func() {
			defer wg.Done()
			_ = snap.TrainedSpamIDs()
		}()
		go func() {
			defer wg.Done()
			snap.ResetTraining()
		}()
	}
	wg.Wait()
}

func TestRecordTrainedPersistsOnlyDone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trained.json")
	RecordTrained(path, map[string]bool{"kept-a": true, "omitted": false, "kept-b": true})

	ledger, err := train.Open(path)
	if err != nil {
		t.Fatalf("train.Open(%q): %v", path, err)
	}
	if ledger.Len() != 2 {
		t.Fatalf("ledger has %d entries, want 2: %v", ledger.Len(), ledger.IDs())
	}
	if !ledger.Has("kept-a") || !ledger.Has("kept-b") {
		t.Errorf("ledger missing done entries: %v", ledger.IDs())
	}
	if ledger.Has("omitted") {
		t.Errorf("ledger recorded unfinished entry: %v", ledger.IDs())
	}
}

func TestRecordTrainedUnwritablePathDoesNotPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("RecordTrained panicked on unwritable path: %v", r)
		}
	}()
	dir := t.TempDir()
	RecordTrained(dir, map[string]bool{"a": true})

	// The directory path must still be a directory, not a file.
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Errorf("directory path was replaced: info=%v err=%v", info, err)
	}
}
