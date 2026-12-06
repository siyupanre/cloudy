package app

import (
	"testing"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/netease"
)

// A song NetEase won't play that the listener kept from a month with VIP,
// its file converted from NCM and so without the song's ID, is found by its
// title, artist and length even with 优先播放本地同名歌曲 off, and is
// neither grey nor skipped; a song NetEase plays still streams then.
func TestUnplayableFromOwnFile(t *testing.T) {
	a := newTestApp()
	vip := netease.Track{ID: 9, Name: "赤と青", Artists: []netease.Artist{{Name: "古賀葵"}}, Duration: 238000, Fee: 1}
	free := netease.Track{ID: 10, Name: "かげくらべの唄", Artists: []netease.Artist{{Name: "大原ゆい子"}}, Duration: 273000}
	file := func(tr netease.Track, path string) download.Item {
		return download.Item{Track: netease.Track{ID: downloadFileID(path), Name: tr.Name, Artists: tr.Artists, Duration: tr.Duration + 300}, Path: path}
	}
	a.lib.items = []download.Item{file(vip, `D:\Music\赤と青.flac`), file(free, `D:\Music\かげくらべの唄.mp3`)}
	a.noteLocalFiles()
	if got := a.localFileFor(vip); got != `D:\Music\赤と青.flac` {
		t.Errorf("VIP song: %q, want its file", got)
	}
	if !a.playableHere(&vip) {
		t.Error("VIP song with its file is grey")
	}
	if got := a.localFileFor(free); got != "" {
		t.Errorf("playable song, not asked to prefer files: %q", got)
	}
	other := vip
	other.Name = "別の歌"
	if a.playableHere(&other) {
		t.Error("VIP song without a file plays")
	}
}

// A file of a song of two artists, its tag joining them, is found by the
// first: read as one name, it never was.
func TestOwnFileOfTwoArtists(t *testing.T) {
	a := newTestApp()
	song := netease.Track{ID: 11, Name: "質問、恋って何でしょうか?", Fee: 1, Duration: 184000,
		Artists: []netease.Artist{{Name: "MARUMOCHI from HoneyWorks"}, {Name: "ハコニワリリィ"}}}
	path := `D:\Music\質問、恋って何でしょうか？.mp3`
	a.lib.items = []download.Item{{Track: netease.Track{ID: downloadFileID(path), Name: "質問、恋って何でしょうか?", Duration: 183771,
		Artists: []netease.Artist{{Name: "MARUMOCHI from HoneyWorks/ハコニワリリィ"}}}, Path: path}}
	a.noteLocalFiles()
	if got := a.localFileFor(song); got != path {
		t.Errorf("got %q, want its file", got)
	}
	for _, tag := range []string{"A、B", "A; B", "A，B", "A & B"} {
		if names := localArtistNames(tag); len(names) != 3 || names[1] != "A" || names[2] != "B" {
			t.Errorf("localArtistNames(%q) = %q", tag, names)
		}
	}
}

// A file with no tags, its name 「Shiggy Jr - サマータイムラブ (夏日之恋)」, is
// NetEase's 「サマータイムラブ」 of 「Shiggy Jr.」: the translation in brackets
// and the stop are no difference.
func TestOwnFileNamedOtherwise(t *testing.T) {
	a := newTestApp()
	song := netease.Track{ID: 12, Name: "サマータイムラブ", Fee: 1, Duration: 256000, Artists: []netease.Artist{{Name: "Shiggy Jr."}}}
	path := `D:\Music\Shiggy Jr - サマータイムラブ (夏日之恋).mp3`
	a.lib.items = []download.Item{{Track: netease.Track{ID: downloadFileID(path), Name: "サマータイムラブ (夏日之恋)", Duration: 255582,
		Artists: []netease.Artist{{Name: "Shiggy Jr"}}}, Path: path}}
	a.noteLocalFiles()
	if got := a.localFileFor(song); got != path {
		t.Errorf("got %q, want its file", got)
	}
	for title, want := range map[string]int{"歌": 1, "歌 (TV size)": 2, "歌（翻译）[Live]": 3, "(全部在括号里)": 1} {
		if got := localTitles(title); len(got) != want {
			t.Errorf("localTitles(%q) = %q", title, got)
		}
	}
}

// A file 匹配本地音乐 found the song of plays for it by its ID, whatever its
// name; and a file changed since is not taken for it.
func TestMatchedFileByID(t *testing.T) {
	a := newTestApp()
	path := `D:\Music\track01.flac`
	a.lmatch.loaded = true
	a.lmatch.found = map[string]localMatchEntry{path: {ID: 77, Size: 1000}}
	a.lib.items = []download.Item{{Track: netease.Track{ID: downloadFileID(path), Name: "track01", Duration: 1}, Path: path, Size: 1000}}
	a.noteLocalFiles()
	song := netease.Track{ID: 77, Name: "本当の名前", Fee: 1, Duration: 200000, Artists: []netease.Artist{{Name: "誰か"}}}
	if got := a.localFileFor(song); got != path {
		t.Errorf("got %q, want the matched file", got)
	}
	a.lib.items[0].Size = 2000
	a.noteLocalFiles()
	if got := a.localFileFor(song); got != "" {
		t.Errorf("a changed file: %q", got)
	}
}

// NetEase's guess is taken only when the file agrees: as long, and with its
// title or its first artist.
func TestLocalMatchAgrees(t *testing.T) {
	file := netease.Track{Name: "サマータイムラブ (夏日之恋)", Duration: 255582, Artists: []netease.Artist{{Name: "Shiggy Jr"}}}
	song := func(name, artist string, ms int64) netease.Track {
		return netease.Track{ID: 1, Name: name, Duration: ms, Artists: []netease.Artist{{Name: artist}}}
	}
	for _, c := range []struct {
		song netease.Track
		want bool
	}{
		{song("サマータイムラブ", "Shiggy Jr.", 256000), true},
		{song("Summertime Love", "Shiggy Jr.", 256000), true}, // its artist
		{song("サマータイムラブ", "Shiggy Jr.", 262000), false},       // 6 seconds longer
		{song("別の歌", "別の人", 256000), false},
	} {
		if got := localMatchAgrees(file, c.song); got != c.want {
			t.Errorf("%s / %s: %v, want %v", c.song.Name, c.song.Artists[0].Name, got, c.want)
		}
	}
}
