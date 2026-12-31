package mailclient

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
)

// ServerUnreached reports whether a request failed before the server was
// reached, so nothing happened there: a message was certainly not accepted, and
// a later flush can deliver it exactly once.
//
// The classification is deliberately narrow:
//   - never reached: DNS failures, a failed dial (including a dial timeout), and
//     connection refused, network unreachable or host unreachable;
//   - everything else: this covers the read-only refusal (a
//     queued message would later be really sent by a flush, defeating
//     --read-only), authentication and permanent server rejections (retrying
//     them only fails again), and timeouts or resets after the connection was
//     made, where the server may already have accepted the message and a
//     retry would send it twice.
//
// Backends wrap transport errors with %w (and net/http's *url.Error unwraps),
// so errors.As reaches the net error beneath them.
func ServerUnreached(err error) bool {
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

// OutcomeUnknown reports whether a request that failed may have been carried
// out all the same, so a send repeated could deliver twice and a move's record
// must be kept: the backend said so
// (ErrSendOutcomeUnknown: a 5xx other than 503, or an unreadable
// answer, at the step that sends), or the connection broke or timed out after
// it was made. A failure before the server was reached, a refusal it answered
// with -- an expired token, a 4xx, a 429 or 503 -- and a read-only refusal
// are not: the message was certainly not sent, and a later flush may send it.
func OutcomeUnknown(err error) bool {
	if err == nil || ServerUnreached(err) || errors.Is(err, ErrReadOnlyOperationBlocked) || errors.Is(err, ErrInteractiveAuthRequired) {
		return false
	}
	for _, ambiguous := range []error{
		ErrSendOutcomeUnknown, syscall.ECONNRESET, syscall.ECONNABORTED, syscall.EPIPE,
		io.ErrUnexpectedEOF, io.EOF, context.DeadlineExceeded,
	} {
		if errors.Is(err, ambiguous) {
			return true
		}
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
