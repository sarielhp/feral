package contacts

import (
	"fmt"
	"sync"
	"testing"

	"github.com/sarielhp/feral/cfg_g"
)

// Each send and archive read the history, added to it and saved it, so of two
// at once one was lost -- and the screener then filed a known person's reply.
func TestConcurrentSendsAreAllRemembered(t *testing.T) {
	config := &cfg_g.Config{Paths: cfg_g.Paths{CacheRoot: t.TempDir()}}
	const sends = 20
	var wg sync.WaitGroup
	for i := range sends {
		wg.Go(func() {
			RecordSentRecipients(config, fmt.Appendf(nil, "To: p%d@people.example\r\nSubject: x\r\n\r\nhi", i))
		})
	}
	wg.Wait()
	hb, err := LoadHistory(DefaultHistoryPath(config))
	if err != nil || len(hb.Entries) != sends {
		t.Errorf("remembered %d of %d recipients, %v", len(hb.Entries), sends, err)
	}
}
