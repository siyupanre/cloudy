package export

import (
	"os"
	"strings"
	"testing"
	"time"
)

// 本地歌曲列表, its 歌曲ID filled in for a file, is a match table.
func TestLocalSongsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 7, 1, 30, 0, 0, time.Local)
	songs := []LocalSong{
		{Path: `C:\Music\Shiggy Jr - サマータイムラブ (夏日之恋).mp3`, Title: "サマータイムラブ (夏日之恋)", Artist: "Shiggy Jr", Seconds: 256, How: "未识别"},
		{Path: `C:\Music\a,"b".flac`, Title: "=1+1", Artist: "X", Seconds: 200, ID: 42, How: "标签里的ID"},
	}
	path, err := WriteLocalSongs(dir, songs, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LocalFolder(dir) + "/匹配说明.txt"); err != nil {
		t.Fatal("no 匹配说明.txt:", err)
	}
	b, _ := os.ReadFile(path)
	text := string(b)
	if !strings.HasPrefix(text, "\uFEFF文件路径,文件名,") || !strings.Contains(text, "'=1+1") {
		t.Fatalf("table:\n%s", text)
	}
	// The listener fills in the first file's song.
	text = strings.Replace(text, "256,,未识别", "256,12345,未识别", 1)
	rows, err := ReadMatchTable(text)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Path != songs[0].Path || rows[0].ID != 12345 || rows[0].Line != 2 ||
		rows[1].Path != songs[1].Path || rows[1].ID != 42 {
		t.Fatalf("rows: %+v", rows)
	}
}

func TestReadMatchTable(t *testing.T) {
	for _, c := range []struct {
		name, text string
		want       []MatchRow
	}{
		{"an AI's two columns", "文件路径,歌曲ID\nC:\\a.mp3,123\nC:\\b.mp3,\nC:\\c.mp3,不确定\n",
			[]MatchRow{{Line: 2, Path: `C:\a.mp3`, ID: 123}, {Line: 4, Path: `C:\c.mp3`, Bad: "不确定"}}},
		{"links and Excel's numbers", "path,song_id\r\n\"C:\\x, y.mp3\",https://music.163.com/#/song?id=77&userid=1\r\nC:\\z.mp3,1.2345E+4\r\nC:\\w.mp3,99.0\r\n",
			[]MatchRow{{Line: 2, Path: `C:\x, y.mp3`, ID: 77}, {Line: 3, Path: `C:\z.mp3`, ID: 12345}, {Line: 4, Path: `C:\w.mp3`, ID: 99}}},
		{"a matched column before the file's own", "文件路径\t歌曲ID\t匹配歌曲ID\nC:\\a.mp3\t1\t2\n",
			[]MatchRow{{Line: 2, Path: `C:\a.mp3`, ID: 2}}},
		{"the playlist table's link column only", "文件路径,歌曲链接\nC:\\a.mp3,https://music.163.com/song?id=5\n",
			[]MatchRow{{Line: 2, Path: `C:\a.mp3`, ID: 5}}},
	} {
		rows, err := ReadMatchTable(c.text)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if len(rows) != len(c.want) {
			t.Errorf("%s: %+v", c.name, rows)
			continue
		}
		for i := range rows {
			if rows[i] != c.want[i] {
				t.Errorf("%s: row %d %+v, want %+v", c.name, i, rows[i], c.want[i])
			}
		}
	}
	if _, err := ReadMatchTable("歌名,歌手\na,b\n"); err != ErrNoColumns {
		t.Errorf("no columns: %v", err)
	}
}

func TestPlaylistMatchAndReport(t *testing.T) {
	dir := t.TempDir()
	at := time.Now()
	path, err := WritePlaylistMatch(dir, []PlaylistSong{{Playlist: "我喜欢的音乐", PlaylistID: 1, No: 1, ID: 9, Title: "歌", State: "灰色·未匹配"}}, at)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "我喜欢的音乐,1,创建,1,9,歌,") || !strings.Contains(string(b), "song?id=9") {
		t.Fatalf("table:\n%s", b)
	}
	path, err = WriteMatchReport(dir, []MatchResult{{Row: MatchRow{Line: 3, Path: "a.mp3", Bad: "x"}, Result: "歌曲ID 无法识别"}}, at)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if !strings.Contains(string(b), "3,a.mp3,x,歌曲ID 无法识别,,") {
		t.Fatalf("report:\n%s", b)
	}
}
