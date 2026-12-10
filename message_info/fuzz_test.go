package message_info

import (
	"bytes"
	"math"
	"testing"
)

// FuzzReadAll reads an index file as damage or a newer build could leave it:
// it must not panic, and what it reads must write back and read again the
// same.
func FuzzReadAll(f *testing.F) {
	var seed bytes.Buffer
	_ = WriteOne(&seed, "m1", Compact{Date: 1, Flags: 2, Override: 1, Checks: 3, BogoScore: 0.5, Stamp: 7})
	_ = WriteOne(&seed, "AAMkAGI2"+string(make([]byte, 140)), Compact{Date: 9})
	f.Add(seed.Bytes())
	f.Add([]byte{Version, 0xff, 0xff})
	f.Add([]byte{0x01})
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := ReadAll(bytes.NewReader(data))
		if err != nil {
			return
		}
		var out bytes.Buffer
		for id, c := range got {
			if writeErr := WriteOne(&out, id, c); writeErr != nil {
				t.Fatalf("a record read back as %q does not write: %v", id, writeErr)
			}
		}
		again, err := ReadAll(&out)
		if err != nil || len(again) != len(got) {
			t.Fatalf("rewritten index reads %d records, %v; want %d", len(again), err, len(got))
		}
		for id, c := range got {
			d, ok := again[id]
			if !ok || d.Date != c.Date || d.Flags != c.Flags || d.Override != c.Override || d.Checks != c.Checks ||
				d.Stamp != c.Stamp || math.Float32bits(d.BogoScore) != math.Float32bits(c.BogoScore) {
				t.Fatalf("record %q: %+v rewritten as %+v", id, c, d)
			}
		}
	})
}
