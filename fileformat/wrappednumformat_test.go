package fileformat

import (
	"errors"
	"testing"
)

// A wrapped file is identified by a "format" key whose value is a JSON
// number (package doc). Integer-valued numbers written as 2.0, 2e0, 1e2 or
// beyond int64 range are still numbers denoting a newer format, so
// RefuseWrapped must refuse them as TooNewError. Today it unmarshals the
// value into a Go int, and any rejection is taken for "not a number", so
// these pass -- and a caller that treats a decode failure as an empty
// ledger (cache.loadPending) then overwrites the newer file on its next
// save instead of leaving it alone.
func TestWrappedNumFormat(t *testing.T) {
	for _, n := range []string{"2.0", "2e0", "1e2", "9223372036854775808", "99999999999999999999999999"} {
		data := `{"format":` + n + `,"entries":{}}`
		var tooNew *TooNewError
		if err := RefuseWrapped("pending_reads.json", []byte(data)); !errors.As(err, &tooNew) {
			t.Errorf("format number %s: RefuseWrapped = %v, want TooNewError", n, err)
		}
	}
}
