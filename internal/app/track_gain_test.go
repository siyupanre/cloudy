package app

import (
	"strings"
	"testing"

	"netease-music-mygo/internal/netease"
)

// A song's own gain is kept by its id, wherever it plays from, a file
// NetEase does not know by its path; 原样 takes it away.
func TestTrackGain(t *testing.T) {
	a := newTestApp()
	song := netease.Track{ID: 7, Name: "A"}
	file := netease.Track{LocalPath: `C:\Music\B.mp3`, Name: "B"}
	a.setTrackGain(song, 6)
	a.setTrackGain(file, -4)
	if g := a.trackGainOf(netease.Track{ID: 7, LocalPath: `D:\x.flac`}); g != 6 {
		t.Errorf("the song from a file: %v, want 6", g)
	}
	if g := a.trackGainOf(netease.Track{LocalPath: `c:\music\b.MP3`}); g != -4 {
		t.Errorf("the file, its path cased otherwise: %v, want -4", g)
	}
	if g := a.trackGainOf(netease.Track{ID: 7, ProgramID: 3}); g != 0 {
		t.Errorf("an episode: %v, want 0", g)
	}
	act, ok := a.trackGainAction(song)
	if !ok || !strings.Contains(act.label, "+6 dB") || len(act.sub) != 1 {
		t.Fatalf("its menu: %+v %v", act, ok)
	}
	checked := 0
	for _, step := range act.sub[0] {
		if step.checked {
			checked++
			if !strings.HasPrefix(step.label, "+6 dB") {
				t.Errorf("checked %q", step.label)
			}
		}
	}
	if checked != 1 {
		t.Errorf("%d checked", checked)
	}
	// It is under 音质, of the song playing: the song menu has no room.
	if q := a.qualityAction(&song); len(q.sub) != 2 || !strings.HasPrefix(q.sub[1][0].label, "单曲音量") || !strings.HasSuffix(q.note, "+6 dB") {
		t.Errorf("音质: %q, %+v", q.note, q.sub)
	}
	a.setTrackGain(song, 0)
	if _, kept := a.settings.TrackGain["7"]; kept || len(a.settings.TrackGain) != 1 {
		t.Errorf("after 原样: %v", a.settings.TrackGain)
	}
}
