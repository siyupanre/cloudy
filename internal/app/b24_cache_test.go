package app

import (
	"os/exec"
	"path/filepath"
	"testing"
)

func TestB24OldIndex(t *testing.T) {
	f, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("optional: needs ffmpeg and libmp3lame")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "demo.mp3")
	cmd := exec.Command(f, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=1000:duration=60:sample_rate=44100", "-ac", "1", "-codec:a", "libmp3lame", "-q:a", "3", "-write_xing", "1", p)
	if b, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("encode %s %v", b, e)
	}
	items, err := scanLibrary([]string{dir}, nil, "", nil)
	if err != nil || len(items) != 1 {
		t.Fatalf("initial scan: %v %d", err, len(items))
	}
	fresh := items[0].Track.Duration
	items[0].Track.Duration = 34287 // legacy duration from the build 24 fixture
	items[0].Timed = false          // as an index before the fix has it (fork)
	next, err := scanLibrary([]string{dir}, items, "", nil)
	if err != nil || len(next) != 1 {
		t.Fatalf("rescan: %v %d", err, len(next))
	}
	t.Logf("fresh=%d ms, seeded legacy index=34287 ms, rescan=%d ms", fresh, next[0].Track.Duration)
	if next[0].Track.Duration < 59850 || next[0].Track.Duration > 60150 {
		t.Error("rescan kept stale duration")
	}
}
