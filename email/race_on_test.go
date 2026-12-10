//go:build race

package email

// raceEnabled reports a build with the race detector, under which sync.Pool
// drops a quarter of what is put back on purpose, so an allocation count
// through a pooled path (regexp keeps its matchers in one) is noise.
const raceEnabled = true
