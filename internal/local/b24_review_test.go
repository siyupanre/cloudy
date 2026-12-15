package local

import (
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestB24Duration(t *testing.T) {
	f, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("optional: needs ffmpeg and libmp3lame")
	}
	for _, c := range []struct{ rate, channels string }{{"44100", "1"}, {"22050", "1"}, {"44100", "2"}, {"22050", "2"}} {
		t.Run(c.rate+"-ch"+c.channels, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "demo.mp3")
			cmd := exec.Command(f, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=1000:duration=60:sample_rate="+c.rate, "-ac", c.channels, "-codec:a", "libmp3lame", "-q:a", "3", "-write_xing", "1", p)
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("encode %s %v", b, e)
			}
			s, e := Read(p)
			if e != nil {
				t.Fatal(e)
			}
			t.Logf("input=60s read=%v", s.Duration)
			if (s.Duration - time.Minute).Abs() > 150*time.Millisecond {
				t.Errorf("duration error: %v", s.Duration-time.Minute)
			}
		})
	}
}
