package when

import (
	"errors"
	"testing"
	"time"
)

var fuzzChicago = loadFuzzChicago()

func loadFuzzChicago() *time.Location {
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		return time.FixedZone("CST", -6*60*60)
	}
	return loc
}

func fuzzLocation(idx uint8) *time.Location {
	switch idx % 3 {
	case 1:
		return fuzzChicago
	case 2:
		return time.FixedZone("UTC+5:30", 19800)
	default:
		return time.UTC
	}
}

func FuzzWhenParseAndFuture(f *testing.F) {
	seeds := []struct {
		input string
		unix  int64
		tzIdx uint8
	}{
		{"tomorrow 8am", 1795000000, 1},
		{"+2h", 1795000000, 0},
		{"+30m", 1795000000, 2},
		{"+1d", 1795000000, 1},
		{"today 17:00", 1795000000, 1},
		{"monday 9am", 1795000000, 1},
		{"2026-11-20 08:00", 1795000000, 1},
		{"2026-03-08 02:30", 1772938800, 1},
		{"2026-11-01 01:30", 1793511000, 1},
		{"-1h", 1795000000, 0},
		{"+999999999d", 1795000000, 2},
		{"", 1795000000, 0},
		{"nonsense", 1795000000, 1},
		{"next friday 23:59", 1795000000, 1},
	}
	for _, s := range seeds {
		f.Add(s.input, s.unix, s.tzIdx)
	}
	f.Fuzz(func(t *testing.T, input string, unixSec int64, tzIdx uint8) {
		loc := fuzzLocation(tzIdx)
		now := time.Unix(946684800+int64(uint64(unixSec)%1577836800), 0).In(loc)
		fut, err := Future(input, now)
		if err == nil && !fut.After(now) {
			t.Fatalf("Future(%q, %v) = %v, not after now", input, now, fut)
		}
		parsed, perr := Parse(input, now)
		if perr != nil {
			return
		}
		if !parsed.After(now) {
			_, ferr := Future(input, now)
			if !errors.Is(ferr, ErrPast) {
				t.Fatalf("Parse(%q, %v) = %v (not future); Future error = %v, want ErrPast",
					input, now, parsed, ferr)
			}
			return
		}
		got, ferr := Future(input, now)
		if ferr != nil {
			t.Fatalf("Parse(%q, %v) = %v; Future error = %v", input, now, parsed, ferr)
		}
		if !got.Equal(parsed) {
			t.Fatalf("Future(%q, %v) = %v, want %v", input, now, got, parsed)
		}
	})
}
