package app

import (
	"testing"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/local"
	"netease-music-mygo/internal/netease"
)

// libFile is the file at path, with no tags, as the library reads it.
func libFile(path string, ms int64) download.Item {
	artist, title := local.NameFromFile(path)
	tr := netease.Track{ID: downloadFileID(path), Name: title, Duration: ms}
	if artist != "" {
		tr.Artists = []netease.Artist{{Name: artist}}
	}
	return download.Item{Track: tr, Path: path}
}

// A file named by its name is read both ways round, and without the
// numbers and marks apps put in names; one with tags as they say only.
func TestNameReadings(t *testing.T) {
	has := func(rs []nameReading, title, artist string) bool {
		for _, r := range rs {
			if r.title == title && r.artist == artist {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		path, title, artist string
	}{
		{`D:\M\色彩 - 坂本真綾.mp3`, "色彩", "坂本真綾"},
		{`D:\M\坂本真綾 - 色彩.mp3`, "色彩", "坂本真綾"},
		{`D:\M\胡彦斌-红颜.mp3`, "红颜", "胡彦斌"},
		{`D:\M\073.杨幂-爱的供养【玄音高端无损】.flac`, "爱的供养", "杨幂"},
		{`D:\M\072 老男孩 筷子兄弟.mp3`, "老男孩", "筷子兄弟"},
		{`D:\M\林宥嘉 - 说谎 [qmms2].mp3`, "说谎", "林宥嘉"},
	} {
		rs := nameReadings(libFile(c.path, 1000))
		if !has(rs, c.title, c.artist) {
			t.Errorf("%s: %+v", c.path, rs)
		}
	}
	tagged := download.Item{Path: `D:\M\x - y.mp3`, Track: netease.Track{Name: "歌", Artists: []netease.Artist{{Name: "人"}}}}
	if rs := nameReadings(tagged); len(rs) != 1 || rs[0] != (nameReading{"歌", "人"}) {
		t.Errorf("tagged: %+v", rs)
	}
}

// A song is found by a file named "title - artist", which Cloudy reads the
// other way round.
func TestFileNamedTitleFirst(t *testing.T) {
	a := newTestApp()
	path := `D:\M\色彩 - 坂本真綾.mp3`
	a.lib.items = []download.Item{libFile(path, 273000)}
	a.noteLocalFiles()
	song := netease.Track{ID: 30284543, Name: "色彩", Artists: []netease.Artist{{Name: "坂本真綾"}}, Duration: 273500, Fee: 1}
	if got := a.localFileFor(song); got != path {
		t.Errorf("found %q", got)
	}
}
