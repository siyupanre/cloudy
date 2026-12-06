package export

import (
	"encoding/csv"
	"errors"
	"io"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Two tables of the listener's own music, which the app fills, as it knows
// the files: 本地歌曲列表, every file and the NetEase song it is known as,
// and 歌单匹配情况, every song of their playlists and whether a file of it
// was found. Handed to another, an AI say, they come back as a match table:
// a file's path and the NetEase song it is, read by ReadMatchTable.

// LocalFolder is the folder of dir the two tables go in.
func LocalFolder(dir string) string { return filepath.Join(dir, "本地音乐匹配") }

// LocalSong is a file of the local music.
type LocalSong struct {
	Path, Title, Artist, Album string
	Seconds                    int
	ID                         int64  // the NetEase song it is known as, 0 for none
	How                        string // how it is known: 标签里的ID, 匹配本地音乐, 手动导入, 未识别
}

var localSongFields = []string{"文件路径", "文件名", "歌名", "歌手", "专辑", "时长(秒)", "歌曲ID", "识别方式"}

// WriteLocalSongs writes songs as 本地歌曲列表, under dir, and returns its
// path.
func WriteLocalSongs(dir string, songs []LocalSong, now time.Time) (string, error) {
	rows := make([]map[string]string, len(songs))
	for i, s := range songs {
		rows[i] = map[string]string{
			"文件路径": s.Path, "文件名": filepath.Base(s.Path), "歌名": s.Title, "歌手": s.Artist, "专辑": s.Album,
			"时长(秒)": strconv.Itoa(s.Seconds), "歌曲ID": idCell(s.ID), "识别方式": s.How,
		}
	}
	path := filepath.Join(LocalFolder(dir), "本地歌曲列表_"+now.Format("20060102-150405")+".csv")
	if err := writeCSV(path, localSongFields, rows, true); err != nil {
		return "", err
	}
	return path, writeMatchHowTo(dir)
}

// PlaylistSong is a song of one of the listener's playlists.
type PlaylistSong struct {
	Playlist   string
	PlaylistID int64
	Saved      bool // a playlist of another's the listener saved
	No         int
	ID         int64
	Title      string
	Artist     string
	Album      string
	Alias      string // NetEase's other names of it, its translation
	Seconds    int
	State      string // 本地·已下载, 本地·按ID, 本地·按歌名, 在线可播, 灰色·未匹配
	File       string
}

var playlistMatchFields = []string{"歌单", "歌单ID", "歌单类型", "歌单内序号", "歌曲ID", "歌名", "歌手", "专辑", "别名/译名", "时长(秒)", "状态", "本地文件", "歌曲链接"}

// WritePlaylistMatch writes songs as 歌单匹配情况, under dir, and returns its
// path.
func WritePlaylistMatch(dir string, songs []PlaylistSong, now time.Time) (string, error) {
	rows := make([]map[string]string, len(songs))
	for i, s := range songs {
		kind := "创建"
		if s.Saved {
			kind = "收藏"
		}
		rows[i] = map[string]string{
			"歌单": s.Playlist, "歌单ID": idCell(s.PlaylistID), "歌单类型": kind, "歌单内序号": strconv.Itoa(s.No),
			"歌曲ID": idCell(s.ID), "歌名": s.Title, "歌手": s.Artist, "专辑": s.Album, "别名/译名": s.Alias,
			"时长(秒)": strconv.Itoa(s.Seconds), "状态": s.State, "本地文件": s.File,
			"歌曲链接": "https://music.163.com/song?id=" + idCell(s.ID),
		}
	}
	path := filepath.Join(LocalFolder(dir), "歌单匹配情况_"+now.Format("20060102-150405")+".csv")
	if err := writeCSV(path, playlistMatchFields, rows, true); err != nil {
		return "", err
	}
	return path, writeMatchHowTo(dir)
}

func idCell(id int64) string {
	if id <= 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

// matchHowTo is what the folder says of the match table, for whoever is
// asked to make one.
const matchHowTo = `本地音乐匹配说明

这个文件夹里有两种表格（用 Excel 或任意文本编辑器都能打开，UTF-8 编码）：

1. 本地歌曲列表_*.csv：本地音乐文件夹里的每个文件。
   “识别方式”为“未识别”的文件，Cloudy 还不知道它对应网易云上的哪首歌。
2. 歌单匹配情况_*.csv：每个歌单里的每首歌。
   “状态”为“灰色·未匹配”的歌，网易云不能播放，也没找到本地文件。

匹配表的格式（交给 AI 或自己填写都可以）：
- 一个 CSV 表格，第一行是表头，至少有两列：“文件路径”和“歌曲ID”。
- 文件路径：照抄本地歌曲列表里的“文件路径”，一个字都不要改。
- 歌曲ID：这个文件对应的网易云歌曲 ID，照抄歌单匹配情况里的“歌曲ID”；
  也可以填歌曲链接，例如 https://music.163.com/song?id=12345。
- 一个文件对应歌单里的多个版本（单曲版和专辑版）时，可以写多行。
- 拿不准的不要填。其他列可以保留，Cloudy 只读这两列。

最简单的做法：直接在本地歌曲列表里，给“未识别”的行填上“歌曲ID”，另存为 CSV。

导入：Cloudy 设置 → 存储 → 本地音乐 → 导入匹配表。
导入时 Cloudy 会向网易云核对每个歌曲 ID：歌曲要存在，时长和文件相差不超过 5 秒才会采用；
核对结果另存为“匹配表导入结果_*.csv”，没采用的行写明了原因。
`

func writeMatchHowTo(dir string) error {
	return writeText(filepath.Join(LocalFolder(dir), "匹配说明.txt"), strings.ReplaceAll(matchHowTo, "\n", "\r\n"), true)
}

// MatchRow is a row of a match table: a file, the NetEase song it is.
type MatchRow struct {
	Line int // its line in the table, from 1 for the header
	Path string
	ID   int64 // 0 where the cell holds no song: Bad says what it held
	Bad  string
}

// ErrNoColumns is a table without a path's column or a song's.
var ErrNoColumns = errors.New("export: the table has no 文件路径 or 歌曲ID column")

// ReadMatchTable reads a match table: CSV, or tab-separated, its first line
// the names of its columns, as WriteLocalSongs writes it with its 歌曲ID
// filled in, or any with a path's column and a song's. Rows with neither
// are left out; one with a path and a cell that is no song is kept, Bad.
func ReadMatchTable(text string) ([]MatchRow, error) {
	text = strings.TrimPrefix(text, "\uFEFF")
	head, _, _ := strings.Cut(text, "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord, r.LazyQuotes, r.ReuseRecord = -1, true, false
	if strings.Count(head, "\t") > strings.Count(head, ",") {
		r.Comma = '\t'
	}
	header, err := r.Read()
	if err != nil {
		return nil, ErrNoColumns
	}
	pathCol, idCol := matchColumns(header)
	if pathCol < 0 || idCol < 0 {
		return nil, ErrNoColumns
	}
	var rows []MatchRow
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return rows, err
		}
		line, _ := r.FieldPos(0)
		var path, cell string
		if pathCol < len(rec) {
			path = strings.TrimSpace(rec[pathCol])
		}
		if idCol < len(rec) {
			cell = strings.TrimSpace(rec[idCol])
		}
		// Written for Excel, a cell may start with its quote (excelSafe).
		path = strings.Trim(strings.TrimPrefix(path, "'"), `"`)
		if path == "" || cell == "" {
			continue
		}
		row := MatchRow{Line: line, Path: path}
		if id := songID(cell); id > 0 {
			row.ID = id
		} else {
			row.Bad = cell
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// matchColumns finds the path's column and the song's among header. A
// column of the matched song, as 匹配歌曲ID, comes before 歌曲ID itself.
func matchColumns(header []string) (pathCol, idCol int) {
	pathCol, idCol = -1, -1
	idRank := 0
	for i, h := range header {
		n := strings.ToLower(strings.Join(strings.Fields(h), ""))
		n = strings.ReplaceAll(strings.ReplaceAll(n, "_", ""), "-", "")
		switch {
		case pathCol < 0 && (strings.Contains(n, "路径") || n == "path" || n == "filepath" || n == "file" || n == "文件"):
			pathCol = i
		case strings.Contains(n, "匹配") && strings.Contains(n, "id") || n == "matchid" || n == "matchedid" || n == "matchsongid":
			if idRank < 3 {
				idCol, idRank = i, 3
			}
		case n == "歌曲id" || n == "网易云id" || n == "网易云歌曲id" || n == "songid" || n == "neteaseid":
			if idRank < 2 {
				idCol, idRank = i, 2
			}
		case n == "id" || strings.Contains(n, "歌曲链接") || n == "url" || n == "link":
			if idRank < 1 {
				idCol, idRank = i, 1
			}
		}
	}
	return pathCol, idCol
}

// songID reads a NetEase song out of a cell: its ID, as Excel may write it
// (12345.0, 1.2345E+4), or a link to its page.
func songID(cell string) int64 {
	if strings.Contains(cell, "id=") {
		cell = strings.Replace(cell, "/#/", "/", 1)
		if u, err := url.Parse(cell); err == nil {
			if id, err := strconv.ParseInt(u.Query().Get("id"), 10, 64); err == nil && id > 0 {
				return id
			}
		}
		return 0
	}
	if id, err := strconv.ParseInt(cell, 10, 64); err == nil {
		return id
	}
	if f, err := strconv.ParseFloat(cell, 64); err == nil && f >= 1 && f < 1e15 && f == float64(int64(f)) {
		return int64(f)
	}
	return 0
}

// MatchResult is what became of a row of a match table, for its report.
type MatchResult struct {
	Row                   MatchRow
	Result                string // 已采用, or why not
	SongTitle, SongArtist string
	Seconds, SongSeconds  int
}

var matchReportFields = []string{"表格行号", "文件路径", "歌曲ID", "结果", "文件时长(秒)", "网易云歌名", "网易云歌手", "网易云时长(秒)"}

// WriteMatchReport writes what became of a match table's rows, under dir,
// and returns its path.
func WriteMatchReport(dir string, results []MatchResult, now time.Time) (string, error) {
	rows := make([]map[string]string, len(results))
	for i, r := range results {
		id := idCell(r.Row.ID)
		if id == "" {
			id = r.Row.Bad
		}
		row := map[string]string{
			"表格行号": strconv.Itoa(r.Row.Line), "文件路径": r.Row.Path, "歌曲ID": id, "结果": r.Result,
			"网易云歌名": r.SongTitle, "网易云歌手": r.SongArtist,
		}
		if r.Seconds > 0 {
			row["文件时长(秒)"] = strconv.Itoa(r.Seconds)
		}
		if r.SongSeconds > 0 {
			row["网易云时长(秒)"] = strconv.Itoa(r.SongSeconds)
		}
		rows[i] = row
	}
	path := filepath.Join(LocalFolder(dir), "匹配表导入结果_"+now.Format("20060102-150405")+".csv")
	return path, writeCSV(path, matchReportFields, rows, true)
}
