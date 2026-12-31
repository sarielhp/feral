package llm

import "testing"

func TestReviewDec29MeetingClock(t *testing.T) {
	for _, tc := range []struct {
		quote string
		h, mi int
		want  bool
	}{
		{"Meet at 3pm", 3, 45, false}, {"Meet at 3pm", 3, 0, false}, {"Meet at 3pm", 15, 45, false},
		{"Meet at 3pm", 15, 0, true}, {"Meet at 3:45 p.m.", 15, 45, true}, {"Meet at noon", 0, 0, false},
		{"Meet at midnight", 0, 0, true}, {"Meet at 15:05", 15, 0, false}, {"Room 3 at 5pm", 15, 0, false},
	} {
		if got := quoteHasClock(tc.quote, tc.h, tc.mi); got != tc.want {
			t.Errorf("%s at %02d:%02d = %v", tc.quote, tc.h, tc.mi, got)
		}
	}
}
