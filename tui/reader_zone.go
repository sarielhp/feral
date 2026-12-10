package tui

import (
	"sync/atomic"
	"time"
)

// readerZoneOverride replaces the reader's clock for a test. Tests used to
// assign time.Local, which every timer in the process reads -- other tests'
// tickers included -- and the race detector failed the release gate on it.
var readerZoneOverride atomic.Pointer[time.Location]

// readerZone is the zone times are shown in for the person reading: their
// local clock, unless a test has set another.
func readerZone() *time.Location {
	if loc := readerZoneOverride.Load(); loc != nil {
		return loc
	}
	return time.Local
}
