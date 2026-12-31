package when

import (
	"testing"
	"time"
)

// New York's clocks go from 2:00 to 3:00 on 2027-03-14, so 2:30 is not a time
// that night. It used to be read as 1:30, an hour before what was asked.
func TestTimeTheClockSkips(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	now := time.Date(2027, 3, 13, 2, 30, 0, 0, loc)
	want := time.Date(2027, 3, 14, 3, 30, 0, 0, loc)
	for _, form := range []string{"2027-03-14 02:30", "tomorrow 2:30am", "sunday 2:30am", "+1d"} {
		if got, parseErr := Parse(form, now); parseErr != nil || !got.Equal(want) {
			t.Errorf("Parse(%q) = %v, %v; want %v", form, got, parseErr, want)
		}
	}
	// The hour that comes twice in autumn is still an hour that was asked for.
	got, err := Parse("2027-11-07 01:30", now)
	if err != nil || got.Hour() != 1 || got.Minute() != 30 {
		t.Errorf("the repeated hour is read as %v, %v", got, err)
	}
}
