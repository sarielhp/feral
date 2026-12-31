package runner

import (
	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
)

// spoolOffline queues a message whose send failed because the server could not
// be reached, and reports whether it did. Any other failure is left to the
// caller to report: queueing it would only retry, or worse, later deliver what
// the session refused to send.
func (s SendService) spoolOffline(dir string, entry outbox.Entry, raw []byte, sendErr error) bool {
	if !mailclient.ServerUnreached(sendErr) {
		return false
	}
	spooled, err := outbox.EnqueueEntry(dir, entry, raw)
	if err != nil {
		s.rep().Warnf("Server unreachable and spooling to the outbox failed: %v", err)
		return false
	}
	if err := outbox.RecordAttempt(dir, spooled.ID, sendErr); err != nil {
		s.rep().Warnf("Recording the failed attempt on outbox entry %s: %v", spooled.ID, err)
	}
	s.rep().Warnf("Server unreachable; spooled to outbox as %s for later flush", spooled.ID)
	return true
}
