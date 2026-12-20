package app

import (
	"testing"
	"time"
)

// The times redraw where clock shows another second, not at whole seconds
// (#602).
func TestNextTimeTick(t *testing.T) {
	ms := time.Millisecond
	for _, tc := range []struct {
		pos, dur time.Duration
		speed    float64
		want     time.Duration
	}{
		// The time played turns over at 0.5 s: clock(0.49) is 0:00,
		// clock(0.5) 0:01.
		{pos: 100 * ms, dur: 0, speed: 1, want: 400 * ms},
		{pos: 600 * ms, dur: 0, speed: 1, want: 900 * ms},
		{pos: 500 * ms, dur: 0, speed: 1, want: time.Second},
		// The time left of 3:20.200 turns over where it is 0.5 s past
		// whole seconds: at 0.7 s of each second played.
		{pos: 100 * ms, dur: 200*time.Second + 200*ms, speed: 1, want: 400 * ms},
		{pos: 600 * ms, dur: 200*time.Second + 200*ms, speed: 1, want: 100 * ms},
		// Twice as fast, half as long.
		{pos: 100 * ms, dur: 0, speed: 2, want: 200 * ms},
	} {
		if got := nextTimeTick(tc.pos, tc.dur, tc.speed) - 10*ms; got != tc.want {
			t.Errorf("nextTimeTick(%v, %v, %v) = %v, want %v", tc.pos, tc.dur, tc.speed, got, tc.want)
		}
	}
	// At each tick, clock shows a time it did not just before.
	dur := 200*time.Second + 200*ms
	for pos := time.Duration(0); pos < 5*time.Second; {
		next := pos + nextTimeTick(pos, dur, 1)
		before := next - 11*ms
		if clock(before) == clock(next) && clock(dur-before) == clock(dur-next) {
			t.Fatalf("tick at %v changes no time shown", next)
		}
		pos = next
	}
}
