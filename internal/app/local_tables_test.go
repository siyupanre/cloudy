package app

import (
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/export"
	"netease-music-mygo/internal/netease"
)

// A match table's rows are taken where NetEase knows the song and it runs
// as long as the file; a file then plays for each song it was given, a
// tagged one for another version of its song too. 本地歌曲列表 says how each
// file is known.
func TestMatchTable(t *testing.T) {
	a := newTestApp()
	a.lmatch.loaded, a.lmatch.found = true, map[string]localMatchEntry{}
	tagged, untagged := `D:\Music\tagged.flac`, `D:\Music\QQ\歌.mp3`
	a.lib.items = []download.Item{
		{Track: netease.Track{ID: 5, Name: "Tagged", Duration: 200000}, Path: tagged, Size: 10},
		{Track: netease.Track{ID: downloadFileID(untagged), Name: "歌", Artists: []netease.Artist{{Name: "某人"}}, Duration: 180000}, Path: untagged, Size: 20},
	}
	a.noteLocalFiles()
	rows := a.localSongRows()
	if len(rows) != 2 || rows[0].ID != 5 || rows[0].How != howTags || rows[1].ID != 0 || rows[1].How != howUnknown || rows[1].Seconds != 180 {
		t.Fatalf("本地歌曲列表: %+v", rows)
	}

	song := func(id int64, ms int64) netease.Track {
		return netease.Track{ID: id, Name: "Song", Duration: ms, Fee: 1, Artists: []netease.Artist{{Name: "Artist"}}}
	}
	songs := map[int64]netease.Track{77: song(77, 182000), 78: song(78, 179000), 79: song(79, 240000), 6: song(6, 201000)}
	table := []export.MatchRow{
		{Line: 2, Path: untagged, ID: 77},
		{Line: 3, Path: strings.ToUpper(untagged), ID: 78}, // another version, the path cased otherwise
		{Line: 4, Path: untagged, ID: 79},                  // a minute longer
		{Line: 5, Path: untagged, ID: 80},                  // no such song
		{Line: 6, Path: tagged, ID: 6},
	}
	results := make([]export.MatchResult, len(table))
	items := []int{1, 1, 1, 1, 0}
	for i := range table {
		results[i].Row = table[i]
	}
	if n := a.takeMatchRows(table, items, songs, results); n != 3 {
		t.Errorf("took %d rows, want 3", n)
	}
	want := []string{"已采用", "已采用", "时长相差", "找不到", "已采用"}
	for i, w := range want {
		if !strings.Contains(results[i].Result, w) {
			t.Errorf("row %d: %q, want %q", i, results[i].Result, w)
		}
	}
	for _, id := range []int64{77, 78} {
		if got := a.localFileFor(song(id, 180000)); got != untagged {
			t.Errorf("song %d: %q", id, got)
		}
	}
	if got := a.localFileFor(song(79, 240000)); got != "" {
		t.Errorf("the longer song: %q", got)
	}
	if got := a.localFileFor(song(6, 201000)); got != tagged {
		t.Errorf("the tagged file's other version: %q", got)
	}
	if got := a.localFileFor(song(5, 200000)); got != tagged {
		t.Errorf("the tagged file's own song: %q", got)
	}
	for _, r := range a.localSongRows() {
		if r.Path == untagged && (r.ID != 77 || r.How != howTable) {
			t.Errorf("after the table: %+v", r)
		}
	}
	// Listed, it is the song it was matched to, by the file's own title.
	for _, tr := range a.lib.tracks {
		if tr.LocalPath == untagged && (tr.ID != 77 || tr.Name != "歌") {
			t.Errorf("listed as %d %q", tr.ID, tr.Name)
		}
	}
	// 匹配本地音乐 leaves what a table said alone.
	if e := a.lmatch.found[untagged]; e.By != matchByTable || len(e.Also) != 1 || e.Also[0] != 78 {
		t.Errorf("kept: %+v", e)
	}
	if a.tableMatches() != 2 {
		t.Errorf("%d files from tables", a.tableMatches())
	}
	a.clearTableMatches()
	if got := a.localFileFor(song(78, 180000)); got != "" || a.tableMatches() != 0 {
		t.Errorf("after clearing: %q, %d", got, a.tableMatches())
	}
}

// A table saved by Excel as GBK, or as UTF-16, reads as written.
func TestTableText(t *testing.T) {
	const text = "文件路径,歌曲ID\r\nD:\\歌.mp3,1\r\n"
	gbk, err := simplifiedchinese.GBK.NewEncoder().String(text)
	if err != nil {
		t.Fatal(err)
	}
	if got := tableText([]byte(gbk)); got != text {
		t.Errorf("GBK: %q", got)
	}
	u16 := []byte{0xff, 0xfe}
	for _, r := range text {
		u16 = append(u16, byte(r), byte(r>>8))
	}
	if got := tableText(u16); got != text {
		t.Errorf("UTF-16: %q", got)
	}
	if got := tableText([]byte(text)); got != text {
		t.Errorf("UTF-8: %q", got)
	}
}

// A file named by NetEase's translation of a song is found by it.
func TestFileByTranslation(t *testing.T) {
	a := newTestApp()
	path := `D:\Music\Shiggy Jr - 夏日之恋.mp3`
	a.lib.items = []download.Item{{Track: netease.Track{ID: downloadFileID(path), Name: "夏日之恋", Artists: []netease.Artist{{Name: "Shiggy Jr"}}, Duration: 255582}, Path: path}}
	a.noteLocalFiles()
	song := netease.Track{ID: 1, Name: "サマータイムラブ", Trans: []string{"夏日之恋"}, Artists: []netease.Artist{{Name: "Shiggy Jr."}}, Duration: 256000, Fee: 1}
	if got, how := a.localFileHow(song, false); got != path || how != localByName {
		t.Errorf("%q %q, want the file by name", got, how)
	}
}
