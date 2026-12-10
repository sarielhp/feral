package runner

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"

	"github.com/sarielhp/feral/mailclient"
	"github.com/sarielhp/feral/outbox"
)

// isOfflineSendError reports whether a SendEmail failure means the server was
// never reached, so the message certainly was not accepted and a later flush
// can deliver it exactly once.
//
// The classification is deliberately narrow:
//   - spooled: DNS failures, a failed dial (including a dial timeout), and
//     connection refused, network unreachable or host unreachable;
//   - not spooled: everything else. That covers the read-only refusal (a
//     queued message would later be really sent by a flush, defeating
//     --read-only), authentication and permanent server rejections (retrying
//     them only fails again), and timeouts or resets after the connection was
//     made, where the server may already have accepted the message and a
//     retry would send it twice.
//
// Backends wrap transport errors with %w (and net/http's *url.Error unwraps),
// so errors.As reaches the net error beneath them.
func isOfflineSendError(err error) bool {
	if err == nil {
		return false
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ENETUNREACH) ||
		errors.Is(err, syscall.EHOSTUNREACH)
}

// spoolOffline queues a message whose send failed because the server could not
// be reached, and reports whether it did. Any other failure is left to the
// caller to report: queueing it would only retry, or worse, later deliver what
// the session refused to send.
func (s SendService) spoolOffline(dir string, entry outbox.Entry, raw []byte, sendErr error) bool {
	if !isOfflineSendError(sendErr) {
		return false
	}
	spooled, err := outbox.Enqueue(dir, entry.Account, entry.To, entry.Subject, raw)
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

// sendOutcomeUnknown reports whether a send that failed may have happened all
// the same, so sending it again could deliver it twice: the backend said so
// (mailclient.ErrSendOutcomeUnknown: a 5xx other than 503, or an unreadable
// answer, at the step that sends), or the connection broke or timed out after
// it was made. A failure before the server was reached, a refusal it answered
// with -- an expired token, a 4xx, a 429 or 503 -- and a read-only refusal
// are not: the message was certainly not sent, and a later flush may send it.
func sendOutcomeUnknown(err error) bool {
	if err == nil || isOfflineSendError(err) || errors.Is(err, mailclient.ErrReadOnlyOperationBlocked) || errors.Is(err, mailclient.ErrInteractiveAuthRequired) {
		return false
	}
	for _, ambiguous := range []error{
		mailclient.ErrSendOutcomeUnknown, syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE,
		io.ErrUnexpectedEOF, io.EOF, context.DeadlineExceeded,
	} {
		if errors.Is(err, ambiguous) {
			return true
		}
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
