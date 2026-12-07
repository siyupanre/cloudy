package app

import (
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/netease"
)

// A file matched by hand plays as its song, for its lyrics, with its own
// title kept and the cover it lacks from NetEase; taken back, it is the
// file again, and its menu offers to match it once more.
func TestMatchFileByHand(t *testing.T) {
	a := newTestApp()
	a.route = route{page: pageLocal}
	a.lmatch.loaded, a.lmatch.found = true, map[string]localMatchEntry{}
	path := `D:\Music\QQ\夏日之恋.mp3`
	a.setLibrary([]download.Item{{Track: netease.Track{ID: downloadFileID(path), Name: "夏日之恋", Duration: 255000}, Path: path, Size: 9}})
	acts := a.libFileActions(a.lib.tracks[0])
	if len(acts) != 2 || acts[0].label != "匹配歌曲信息…" || acts[1].label != "置顶" {
		t.Fatalf("menu: %+v", acts)
	}
	song := netease.Track{ID: 77, Name: "サマータイムラブ", Artists: []netease.Artist{{ID: 1, Name: "Shiggy Jr."}},
		Album: netease.Album{ID: 2, Name: "ALL ABOUT POP", PicURL: "https://p1.music.126.net/x.jpg"}, Duration: 256000}
	a.setLocalMatch(a.lib.items[0], song)
	tr := a.lib.tracks[0]
	// Named only by its file's name, it takes NetEase's title.
	if tr.ID != 77 || tr.Name != "サマータイムラブ" || tr.Album.PicURL != song.Album.PicURL || tr.LocalPath != path || tr.ArtistNames() != "Shiggy Jr." {
		t.Fatalf("matched: %+v", tr)
	}
	if got := a.localFileFor(song); got != path {
		t.Errorf("the song's file: %q", got)
	}
	acts = a.libFileActions(tr)
	if len(acts) != 2 || acts[0].label != "还原歌曲信息" {
		t.Fatalf("matched menu: %+v", acts)
	}
	acts[0].do()
	if tr := a.lib.tracks[0]; tr.ID > 0 || tr.Album.PicURL != "" {
		t.Errorf("taken back: %+v", tr)
	}
	if e := a.lmatch.found[path]; e.By != matchUndone || e.ID != 0 {
		t.Errorf("kept: %+v", e)
	}
	if acts := a.libFileActions(a.lib.tracks[0]); acts[0].label != "匹配歌曲信息…" {
		t.Errorf("menu after: %+v", acts)
	}
}

// Pinned songs list first, the last pinned at the top: the page plays, and
// shows its cover, from there.
func TestPinLocalSongs(t *testing.T) {
	a := newTestApp()
	a.route = route{page: pageLocal}
	a.lmatch.loaded, a.lmatch.found = true, map[string]localMatchEntry{}
	now := time.Now()
	var items []download.Item
	for i, name := range []string{"新", "中", "旧"} {
		p := `D:\M\` + name + ".mp3"
		items = append(items, download.Item{Track: netease.Track{ID: downloadFileID(p), Name: name}, Path: p, At: now.Add(-time.Duration(i) * time.Hour)})
	}
	a.setLibrary(items)
	names := func() string {
		var s []string
		for _, tr := range a.lib.tracks {
			s = append(s, tr.Name)
		}
		return strings.Join(s, ",")
	}
	if got := names(); got != "新,中,旧" {
		t.Fatalf("at first: %s", got)
	}
	a.setPinned(`D:\M\旧.mp3`, true)
	a.setPinned(`D:\M\中.mp3`, true)
	if got := names(); got != "中,旧,新" {
		t.Errorf("pinned: %s", got)
	}
	if !a.pinned(`d:\m\旧.MP3`) && !a.pinned(`D:\M\旧.mp3`) {
		t.Error("not pinned")
	}
	a.setPinned(`D:\M\中.mp3`, false)
	if got := names(); got != "旧,新,中" {
		t.Errorf("one taken off: %s", got)
	}
	if a.lib.items[0].Path != `D:\M\旧.mp3` {
		t.Errorf("the items follow: %s", a.lib.items[0].Path)
	}
}

// Files of one title, but for the marks of a copy, and one first artist, or
// of one NetEase song, are found together; another artist's is not.
func TestFindLocalDuplicates(t *testing.T) {
	item := func(path, name, artist string, id int64) download.Item {
		tr := netease.Track{ID: id, Name: name}
		if artist != "" {
			tr.Artists = []netease.Artist{{Name: artist}}
		}
		return download.Item{Track: tr, Path: path}
	}
	items := []download.Item{
		item(`D:\a\歌.mp3`, "歌", "甲", -1),
		item(`D:\b\歌.flac`, "歌", "甲/乙", -2),
		item(`D:\a\歌 (1).mp3`, "歌 (1)", "甲", -3),
		item(`D:\a\歌 - 副本.m4a`, "歌 - 副本", "甲", -4),
		item(`D:\c\歌.mp3`, "歌", "丙", -5),
		item(`D:\c\Song.mp3`, "Song", "X", 5),
		item(`D:\c\别名.flac`, "别名", "Y", -6),
		item(`D:\c\Carbon Copy.mp3`, "Carbon Copy", "Z", -7),
		item(`D:\c\Carbon.mp3`, "Carbon", "Z", -8),
	}
	matched := map[string]int64{`D:\c\别名.flac`: 5}
	groups := findLocalDuplicates(items, func(it download.Item) int64 {
		if it.Track.ID > 0 {
			return it.Track.ID
		}
		return matched[it.Path]
	})
	if len(groups) != 2 {
		t.Fatalf("%d groups: %+v", len(groups), groups)
	}
	var sizes []int
	for _, g := range groups {
		sizes = append(sizes, len(g.items))
		if g.title == "歌" && len(g.items) != 4 {
			t.Errorf("歌: %+v", g.items)
		}
	}
	if sizes[0]+sizes[1] != 6 {
		t.Errorf("sizes %v", sizes)
	}
	if text := dupesText(groups); !strings.Contains(text, `D:\a\歌 (1).mp3`) || !strings.Contains(text, "MP3") {
		t.Errorf("text:\n%s", text)
	}
}
