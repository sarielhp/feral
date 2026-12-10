package backendtest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestFaultTransport_EachFault(t *testing.T) {
	const body = `{"ok":"0123456789"}`
	for _, f := range Faults {
		t.Run(f.String(), func(t *testing.T) {
			ft := &FaultTransport{Next: OKTransport([]byte(body)), Fault: f, Times: 1}
			ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.com/x", nil)
			resp, err := ft.RoundTrip(req)
			switch f {
			case FaultReset:
				if !IsReset(err) {
					t.Fatalf("err = %v, want a reset", err)
				}
			case FaultStall:
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("err = %v, want the context's deadline", err)
				}
			case FaultTruncated:
				got, readErr := io.ReadAll(resp.Body)
				if !errors.Is(readErr, io.ErrUnexpectedEOF) || len(got) != len(body)/2 {
					t.Fatalf("read %q, %v; want half the body and an unexpected EOF", got, readErr)
				}
			default:
				if err != nil || resp.StatusCode == 0 {
					t.Fatalf("resp %v, err %v", resp, err)
				}
			}
			// Times: 1 lets the second request through.
			req2, _ := http.NewRequest(http.MethodGet, "https://example.com/x", nil)
			resp2, err := ft.RoundTrip(req2)
			if err != nil || resp2.StatusCode != http.StatusOK || ft.Matched() != 2 || ft.Failed() != 1 {
				t.Fatalf("second request: %v, %v; matched %d failed %d", resp2, err, ft.Matched(), ft.Failed())
			}
		})
	}
}
