package app

import (
	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/export"
	"netease-music-mygo/internal/local"
	"netease-music-mygo/internal/netease"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestB24DurationImport(t *testing.T) {
	f, e := exec.LookPath("ffmpeg")
	if e != nil {
		t.Skip("optional: needs ffmpeg and libmp3lame")
	}
	for _, ch := range []string{"1", "2"} {
		t.Run("channels_"+ch, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, "demo.mp3")
			cmd := exec.Command(f, "-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=1000:duration=60:sample_rate=44100", "-ac", ch, "-codec:a", "libmp3lame", "-q:a", "3", "-write_xing", "1", p)
			if b, e := cmd.CombinedOutput(); e != nil {
				t.Fatalf("encode %s %v", b, e)
			}
			s, e := local.Read(p)
			if e != nil {
				t.Fatal(e)
			}
			prev := localMatchFile
			defer func() { localMatchFile = prev }()
			a := newTestApp()
			localMatchFile = func() string { return filepath.Join(dir, "test-table.json") }
			a.loadLocalMatches()
			a.lib.items = []download.Item{{Path: p, Track: downloadFileTrack(*s, dir)}}
			rows := []export.MatchRow{{Path: p, ID: 73}}
			result := make([]export.MatchResult, 1)
			n := a.takeMatchRows(rows, []int{0}, map[int64]netease.Track{73: {ID: 73, Duration: 60000}}, result)
			t.Logf("input=60s measured=%v accepted=%d reason=%s", s.Duration, n, result[0].Result)
			if n != 1 {
				t.Error("rejected a duration-matched file")
			}
		})
	}
}
