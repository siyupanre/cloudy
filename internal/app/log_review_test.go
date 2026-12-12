package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
)

// Opening Now Playing must not query the comments backend with a local file key.
func TestLogReviewLocalComments(t *testing.T) {
	old := threadComments
	defer func() { threadComments = old }()
	for _, tc := range []struct {
		name string
		id   int64
		want string
	}{
		{"online", 12, "R_SO_4_12"},
		{"local", downloadFileID("demo.flac"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := make(chan string, 8)
			threadComments = func(thread string, offset, limit int) (*netease.Comments, error) {
				asked <- thread
				return &netease.Comments{}, nil
			}
			a := newTestApp()
			a.settings = defaultSettings()
			a.pl.Cue([]netease.Track{{ID: tc.id, Name: "demo", Duration: 600000}})
			a.pl.SetLyrics(nil)
			a.nowPlaying = true
			tt := ui.NewTester(a.view, 1200, 800)
			tt.Advance(time.Second)
			tt.Frame()
			select {
			case got := <-asked:
				if got != tc.want {
					t.Errorf("unexpected comment query %q, expected %q", got, tc.want)
				}
			case <-time.After(400 * time.Millisecond):
				if tc.want != "" {
					t.Error("missing online comment query")
				}
			}
		})
	}
}
