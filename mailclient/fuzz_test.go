package mailclient

import "testing"

// FuzzCacheModel runs TestCacheModel_IndexFollowsTheServer's random sequences
// for as many seeds as the fuzzer cares to try, each longer than the gate's:
// after every step, each folder's index holds what the server holds there.
func FuzzCacheModel(f *testing.F) {
	for seed := range uint64(4) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, seed uint64) {
		for _, style := range []modelStyle{labelStyle, folderStyle} {
			for _, readOnly := range []bool{false, true} {
				r := newModelRun(t, seed, style, readOnly)
				for range 80 {
					r.step()
					if !r.check() {
						t.Fatalf("seed %d, %s, read-only=%v", seed, style, readOnly)
					}
				}
			}
		}
	})
}
