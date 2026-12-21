package app

import (
	"testing"
	"time"
)

// Seeked to the start of a line, the player's position stands still a while
// before the output goes: the clock waits for it rather than running ahead
// and snapping back each time it was 60 ms off, which stepped the singing
// back and forth (#551). Sent back further, as by a seek, it follows.
func TestLyricClockNeverStepsBackAfterASeek(t *testing.T) {
	var k lyricClock
	var song int64 = 1
	now := time.Unix(1000, 0)
	frame := 16 * time.Millisecond
	at := 30 * time.Second
	last := k.read(now, at, song, true, 1)
	// 300 ms of the output not going yet, then going.
	for i := 1; i < 60; i++ {
		now = now.Add(frame)
		pos := at
		if gone := time.Duration(i)*frame - 300*time.Millisecond; gone > 0 {
			pos += gone
		}
		got := k.read(now, pos, song, true, 1)
		if got < last {
			t.Fatalf("frame %d: the lyrics went back from %v to %v", i, last, got)
		}
		if got-pos > 2*lyricClockJump {
			t.Fatalf("frame %d: %v ahead of the music at %v", i, got, pos)
		}
		last = got
	}
	// A seek back two seconds is followed at once.
	now = now.Add(frame)
	if got := k.read(now, last-2*time.Second, song, true, 1); got != last-2*time.Second {
		t.Fatalf("after a seek back: %v, want %v", got, last-2*time.Second)
	}
}

// A seek back by less than the clock waits out, as a click on the start of
// the line sung, is shown at once, not held until the music catches up; a
// position falling behind with no seek is still waited for (fork, after
// the review of build-26).
func TestLyricClockFollowsASeekBack(t *testing.T) {
	for _, back := range []time.Duration{100 * time.Millisecond, 300 * time.Millisecond, 490 * time.Millisecond} {
		var k lyricClock
		now := time.Unix(42, 0)
		at := 30 * time.Second
		k.moved(0, 0)
		k.read(now, at, 7, true, 1)
		now = now.Add(16 * time.Millisecond)
		k.moved(1, 0)
		if got := k.read(now, at-back, 7, true, 1); got != at-back {
			t.Errorf("seek back %v: shown %v, want %v", back, got, at-back)
		}
		now = now.Add(16 * time.Millisecond)
		if got := k.read(now, at-back-200*time.Millisecond, 7, true, 1); got < at-back {
			t.Errorf("no seek: went back to %v", got)
		}
	}
}
