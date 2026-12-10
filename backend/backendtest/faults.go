package backendtest

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"sync"
	"syscall"
)

// Fault is one way the network or a server fails a request.
type Fault int

const (
	// FaultNone passes the request through.
	FaultNone Fault = iota
	// FaultThrottle answers 429 with Retry-After: 0.
	FaultThrottle
	// FaultServerError answers 500.
	FaultServerError
	// FaultUnavailable answers 503, which most clients retry.
	FaultUnavailable
	// FaultTruncated passes the request through but cuts the response body
	// off halfway, ending in io.ErrUnexpectedEOF -- a connection dropped
	// mid-download.
	FaultTruncated
	// FaultGarbage answers 200 with a body that is neither the JSON nor the
	// message asked for -- a captive portal or a broken proxy.
	FaultGarbage
	// FaultReset fails the request with a connection reset; the server may or
	// may not have acted on it, which is the ambiguous case for a create.
	FaultReset
	// FaultStall waits for the request's context to end and fails with its
	// error: a server that stopped answering.
	FaultStall
)

// Faults are every fault, for a table that tries each.
var Faults = []Fault{FaultThrottle, FaultServerError, FaultUnavailable, FaultTruncated, FaultGarbage, FaultReset, FaultStall}

func (f Fault) String() string {
	return [...]string{"none", "429", "500", "503", "truncated", "garbage 200", "reset", "stall"}[f]
}

// FaultTransport sends requests to Next, failing those Match picks with
// Fault. Match nil picks every request; Times > 0 fails only that many
// before passing the rest through, so a retry can be seen to succeed. It
// counts what it saw, so a test can tell a retried create from a single one.
type FaultTransport struct {
	Next  http.RoundTripper
	Fault Fault
	Match func(*http.Request) bool
	Times int

	mu      sync.Mutex
	matched int
	failed  int
}

// Matched is how many requests Match picked, failed or not.
func (t *FaultTransport) Matched() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.matched
}

// Failed is how many requests the fault was applied to.
func (t *FaultTransport) Failed() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.failed
}

// pick reports whether req is to fail.
func (t *FaultTransport) pick(req *http.Request) bool {
	if t.Match != nil && !t.Match(req) {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.matched++
	if t.Fault == FaultNone || (t.Times > 0 && t.failed >= t.Times) {
		return false
	}
	t.failed++
	return true
}

// RoundTrip applies the fault to a picked request.
func (t *FaultTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !t.pick(req) {
		return t.Next.RoundTrip(req)
	}
	switch t.Fault {
	case FaultThrottle:
		return status(req, http.StatusTooManyRequests, `{"error":{"code":429,"message":"slow down"}}`), nil
	case FaultServerError:
		return status(req, http.StatusInternalServerError, `{"error":{"code":500,"message":"boom"}}`), nil
	case FaultUnavailable:
		return status(req, http.StatusServiceUnavailable, `{"error":{"code":503,"message":"later"}}`), nil
	case FaultGarbage:
		return status(req, http.StatusOK, "<html><body>Sign in to the hotel Wi-Fi</body></html>"), nil
	case FaultReset:
		drain(req)
		return nil, &resetError{}
	case FaultStall:
		drain(req)
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	resp, err := t.Next.RoundTrip(req)
	if err != nil {
		return resp, err
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body[:len(body)/2]), errReader{io.ErrUnexpectedEOF}))
	return resp, nil
}

// resetError is a connection reset, as net reports one.
type resetError struct{}

func (*resetError) Error() string   { return "read tcp: connection reset by peer" }
func (*resetError) Unwrap() error   { return syscall.ECONNRESET }
func (*resetError) Timeout() bool   { return false }
func (*resetError) Temporary() bool { return true }

func status(req *http.Request, code int, body string) *http.Response {
	drain(req)
	h := make(http.Header)
	h.Set("Content-Type", "application/json")
	if code == http.StatusTooManyRequests || code == http.StatusServiceUnavailable {
		h.Set("Retry-After", "0")
	}
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Header: h,
		Body: io.NopCloser(bytes.NewReader([]byte(body))), Request: req}
}

// drain reads the request body, as a server would before failing it.
func drain(req *http.Request) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
		_ = req.Body.Close()
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// IsReset reports whether err is the reset FaultReset produces.
func IsReset(err error) bool { return errors.Is(err, syscall.ECONNRESET) }
