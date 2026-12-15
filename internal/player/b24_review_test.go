package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

func TestB24SyntheticMP3(t *testing.T) {
	f, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("optional: needs ffmpeg and libmp3lame")
	}
	for _, tc := range []struct {
		label          string
		rate, channels int
		flag, value    string
	}{
		{"44100-cbr", 44100, 2, "-b:a", "128k"}, {"48000-vbr", 48000, 2, "-q:a", "3"}, {"32000-cbr", 32000, 2, "-b:a", "96k"}, {"22050-mono", 22050, 1, "-b:a", "48k"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			rate := strconv.Itoa(tc.rate)
			path := filepath.Join(t.TempDir(), "sound.mp3")
			cmd := exec.Command(f, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "anoisesrc=duration=9:seed=137:amplitude=0.3:sample_rate="+rate, "-ac", strconv.Itoa(tc.channels), "-codec:a", "libmp3lame", tc.flag, tc.value, path)
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("encode: %s %v", b, e)
			}
			b, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			s, e := openMP3Stream(downloaded(b), 9000)
			if e != nil {
				t.Fatal(e)
			}
			defer s.Close()
			all := readAll(t, s)
			r := int64(tc.rate)
			for _, at := range []int64{4*1152 + 1, 7*r + 331, r + 23, 5*r - 1, 2 * r, 8*r + 337} {
				if e := s.SetPosition(at); e != nil {
					t.Fatal(e)
				}
				buf := make([]float32, 4096)
				n := 0
				for n < len(buf) {
					k, e := s.Read(buf[n:])
					n += k
					if e != nil || k == 0 {
						break
					}
				}
				if n != len(buf) || 2*int(at)+n > len(all) {
					t.Fatalf("not enough samples at %d", at)
				}
				want := all[2*at : 2*at+int64(n)]
				if !slices.Equal(buf, want) {
					t.Errorf("position=%d maxDiff=%g", at, maxDiff(buf, want))
				}
			}
		})
	}
}
