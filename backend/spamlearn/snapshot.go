package spamlearn

import (
	"fmt"
	"slices"
	"sync"

	"github.com/sarielhp/feral/email"
)

// Snapshot limits filing to IDs confirmed by one training run.
type Snapshot struct {
	mu  sync.Mutex
	ids []email.ID
}

// ResetTraining drops the previous snapshot even if this attempt fails.
func (s *Snapshot) ResetTraining() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = nil
}

// FinishTraining retains successful IDs and reports missing or failed input.
// Skipped messages, including known blacklist entries, stay in place.
func (s *Snapshot) FinishTraining(ids []email.ID, trained map[string]bool, skipped int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = nil
	for _, id := range ids {
		if trained[string(id)] {
			s.ids = append(s.ids, id)
		}
	}
	if failed := len(ids) - skipped - len(s.ids); failed > 0 {
		return fmt.Errorf("training failed for %d messages", failed)
	}
	return nil
}

// TrainedSpamIDs returns a copy of the last completed training snapshot.
func (s *Snapshot) TrainedSpamIDs() []email.ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ids)
}
