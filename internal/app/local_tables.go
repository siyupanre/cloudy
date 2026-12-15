package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"golang.org/x/text/encoding/simplifiedchinese"

	"netease-music-mygo/internal/export"
	"netease-music-mygo/internal/netease"
)

// The local music as tables, for another, an AI say, to pair the files
// Cloudy could not tell with the songs of the listener's playlists (fork):
// 本地歌曲列表 and 歌单匹配情况 go out as exports (exports.go), and what was
// paired comes back as a match table, 导入匹配表. Each song it names is
// checked with NetEase first, as long as the file to 5 seconds: a song an
// AI made up, or another of the name, is not taken.

// How a file of the local music is known, in 本地歌曲列表.
const (
	howTags       = "标签里的ID"
	howMatched    = "匹配本地音乐"
	howTable      = "手动导入"
	howUnknown    = "未识别"
	howDownloaded = "Cloudy 下载"
)

// importSlack is how far apart a file and the song a table names may run.
const importSlack = 5000

// localSongRows are the files of the local music, and the downloads not
// among them, as 本地歌曲列表 lists them.
func (a *app) localSongRows() []export.LocalSong {
	a.loadLocalMatches()
	var rows []export.LocalSong
	seen := map[string]bool{}
	row := func(tr netease.Track, path string) export.LocalSong {
		return export.LocalSong{Path: path, Title: tr.Name, Artist: tr.ArtistNames(), Album: tr.Album.Name,
			Seconds: int((tr.Duration + 500) / 1000)}
	}
	for _, it := range a.lib.items {
		seen[pathKey(it.Path)] = true
		r := row(it.Track, it.Path)
		e, matched := a.localMatchOf(it.Path, it.Size)
		switch {
		case it.Track.ID > 0:
			r.ID, r.How = it.Track.ID, howTags
		case matched && e.By == matchByTable:
			r.ID, r.How = e.ID, howTable
		case matched && e.By == matchByHand:
			r.ID, r.How = e.ID, "手动匹配"
		case matched:
			r.ID, r.How = e.ID, howMatched
		default:
			r.How = howUnknown
		}
		rows = append(rows, r)
	}
	for _, it := range a.dl.items {
		if seen[pathKey(it.Path)] {
			continue
		}
		r := row(it.Track, it.Path)
		r.ID, r.How = it.Track.ID, howDownloaded
		rows = append(rows, r)
	}
	return rows
}

// pathKey is a path as Windows tells files apart: in any case.
func pathKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

// playlistMatchRows are the songs of the listener's playlists, made and
// saved, and whether a file of each was found, as 歌单匹配情况 lists them.
// Off the main thread.
func (a *app) playlistMatchRows(ctx context.Context, uid int64, log func(string)) ([]export.PlaylistSong, error) {
	log("读取歌单列表…")
	made, saved, err := netease.UserPlaylists(uid)
	if err != nil {
		return nil, err
	}
	type list struct {
		netease.Playlist
		saved bool
	}
	var lists []list
	for _, p := range made {
		lists = append(lists, list{p, false})
	}
	for _, p := range saved {
		lists = append(lists, list{p, true})
	}
	var rows []export.PlaylistSong
	failed := 0
	for i, l := range lists {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		log(fmt.Sprintf("歌单 %d/%d：%s", i+1, len(lists), l.Name))
		pl, err := netease.PlaylistDetail(l.ID)
		if err != nil {
			netease.DiagNote("EXPORT playlist %d: %v", l.ID, err)
			failed++
			continue
		}
		for n, tr := range pl.Tracks {
			path, how := a.localFileHow(tr, true)
			state := how
			switch {
			case path != "":
			case tr.Playable():
				state = "在线可播"
			default:
				state = "灰色·未匹配"
			}
			rows = append(rows, export.PlaylistSong{
				Playlist: l.Name, PlaylistID: l.ID, Saved: l.saved, No: n + 1, ID: tr.ID,
				Title: tr.Name, Artist: tr.ArtistNames(), Album: tr.Album.Name,
				Alias:   strings.Join(append(append([]string{}, tr.Trans...), tr.Alias...), " / "),
				Seconds: int((tr.Duration + 500) / 1000), State: state, File: path,
			})
		}
	}
	if failed > 0 && failed == len(lists) {
		return nil, &export.Failure{Msg: "没能读取歌单，请检查网络后再试"}
	}
	if failed > 0 {
		log(fmt.Sprintf("有 %d 个歌单没能读取", failed))
	}
	return rows, nil
}

// importMatchTable asks for a match table, and takes what it says.
func (a *app) importMatchTable() {
	if a.lmatch.importing {
		return
	}
	if len(a.lib.items) == 0 {
		a.say("match-table", "本地音乐里还没有文件")
		return
	}
	start := export.LocalFolder(a.exportFolder())
	if _, err := os.Stat(start); err != nil {
		start = a.exportFolder()
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:      a.win,
			Title:       "选择匹配表",
			DefaultPath: start,
			ButtonLabel: "导入",
			Filters:     []mygo.FileFilter{{Name: "表格", Extensions: []string{"csv", "tsv", "txt"}}},
		})
		if err != nil || len(paths) == 0 || paths[0] == "" {
			return
		}
		b, err := os.ReadFile(paths[0])
		var rows []export.MatchRow
		if err == nil {
			rows, err = export.ReadMatchTable(tableText(b))
		}
		a.post(func() {
			switch {
			case errors.Is(err, export.ErrNoColumns):
				a.say("match-table", "表格里没有“文件路径”和“歌曲ID”两列")
			case err != nil:
				a.say("match-table", "读不了这个表格："+err.Error())
			case len(rows) == 0:
				a.say("match-table", "表格里没有填了歌曲ID的行")
			default:
				a.applyMatchTable(rows)
			}
		})
	}()
}

// tableText is a table's text, whatever it was saved as: UTF-8, Excel's
// UTF-16, or GBK, as Excel saves a CSV on a Chinese Windows.
func tableText(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xff && b[1] == 0xfe || b[0] == 0xfe && b[1] == 0xff) {
		big := b[0] == 0xfe
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if big {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			} else {
				u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
			}
		}
		return string(utf16.Decode(u))
	}
	if !utf8.Valid(b) {
		if d, err := simplifiedchinese.GBK.NewDecoder().Bytes(b); err == nil {
			return string(d)
		}
	}
	return string(b)
}

// applyMatchTable checks the rows of a match table with NetEase, keeps
// those that hold, and writes what became of each beside the tables.
func (a *app) applyMatchTable(rows []export.MatchRow) {
	a.loadLocalMatches()
	byPath := map[string]int{}
	for i, it := range a.lib.items {
		byPath[pathKey(it.Path)] = i
	}
	results := make([]export.MatchResult, len(rows))
	items := make([]int, len(rows)) // the library's item of each row, -1 for none
	var ids []int64
	asked := map[int64]bool{}
	for i, r := range rows {
		results[i].Row, items[i] = r, -1
		at, ok := byPath[pathKey(r.Path)]
		switch {
		case r.Bad != "":
			results[i].Result = "歌曲ID 无法识别"
		case !ok:
			results[i].Result = "本地音乐里没有这个文件"
		default:
			it := a.lib.items[at]
			results[i].Seconds = int((it.Track.Duration + 500) / 1000)
			if r.ID == it.Track.ID {
				results[i].Result = "文件标签里已经是这首歌"
				continue
			}
			items[i] = at
			if !asked[r.ID] {
				asked[r.ID] = true
				ids = append(ids, r.ID)
			}
		}
	}
	a.lmatch.importing = true
	sentAt := time.Now().Unix()
	a.say("match-table", fmt.Sprintf("正在向网易云核对 %d 首歌…", len(ids)))
	dir := a.exportFolder()
	gen := a.accountGen
	go func() {
		songs := map[int64]netease.Track{}
		var err error
		if len(ids) > 0 {
			var got []netease.Track
			got, err = netease.SongDetails(ids)
			for _, s := range got {
				songs[s.ID] = s
			}
		}
		a.post(func() {
			a.lmatch.importing = false
			if gen != a.accountGen {
				return
			}
			if len(ids) > 0 && len(songs) == 0 && err != nil {
				a.say("match-table", "无法连接网易云核对歌曲，没有导入，请稍后再试")
				return
			}
			if a.lmatch.clearedAt >= sentAt {
				a.say("match-table", "核对期间清除了导入的匹配，这张表没有采用")
				return
			}
			// A batch that failed: its songs were not checked, not found
			// missing (fork).
			a.lmatch.unchecked = nil
			if err != nil {
				a.lmatch.unchecked = map[int64]bool{}
				for _, id := range ids {
					if _, ok := songs[id]; !ok {
						a.lmatch.unchecked[id] = true
					}
				}
				netease.DiagNote("MATCH table: %d of %d songs not checked: %v", len(a.lmatch.unchecked), len(ids), err)
			}
			a.lmatch.importAt = sentAt
			taken := a.takeMatchRows(rows, items, songs, results)
			a.lmatch.importAt, a.lmatch.unchecked = 0, nil
			report, werr := export.WriteMatchReport(dir, results, time.Now())
			a.lmatch.imported = fmt.Sprintf("上次导入采用 %d 行，共 %d 行", taken, len(rows))
			msg := fmt.Sprintf("匹配表导入完成：%d 行中采用 %d 行", len(rows), taken)
			if taken < len(rows) && werr == nil {
				msg += "，其余的原因见" + filepath.Base(report)
			}
			a.say("match-table", msg)
			a.redraw()
		})
	}()
}

// takeMatchRows keeps the rows whose songs NetEase knows, as long as their
// files, saying in results what became of each, and returns how many: none,
// if they could not be saved. items says which rows were of a file of the
// local music as they were sent to be checked (-1 for none); the file is
// found again by the row's path, the local music being as it is now
// (fork, after the review of build-21: pinned, scanned again or with a file
// taken away meanwhile, a row's song had gone to another file, or the app
// down).
func (a *app) takeMatchRows(rows []export.MatchRow, items []int, songs map[int64]netease.Track, results []export.MatchResult) int {
	now := time.Now().Unix()
	byPath := make(map[string]int, len(a.lib.items))
	for i, it := range a.lib.items {
		byPath[pathKey(it.Path)] = i
	}
	before := map[string]*localMatchEntry{} // what the files had, to go back to
	fresh := map[string]bool{}              // files this table gave a song
	// A file one of whose songs could not be checked, a batch failing,
	// keeps the songs it had, all of them, rather than some of the table's
	// (fork, after the review of build-24): taken file by file.
	partly := map[string]bool{}
	for i, r := range rows {
		if i < len(items) && items[i] >= 0 && a.lmatch.unchecked[r.ID] {
			partly[pathKey(r.Path)] = true
		}
	}
	taken := 0
	for i, r := range rows {
		if i >= len(items) || items[i] < 0 {
			continue
		}
		if partly[pathKey(r.Path)] {
			results[i].Result = "这个文件有歌没能向网易云核对（网络问题），保留原来的匹配，稍后重新导入即可"
			continue
		}
		at, ok := byPath[pathKey(r.Path)]
		if !ok {
			results[i].Result = "核对期间这个文件不在本地音乐里了，没有采用"
			continue
		}
		it := a.lib.items[at]
		if e, had := a.lmatch.found[it.Path]; had && a.lmatch.importAt > 0 && e.At >= a.lmatch.importAt && (e.By == matchByHand || e.By == matchUndone) {
			results[i].Result = "核对期间手动改过这个文件的匹配，没有覆盖"
			continue
		}
		song, ok := songs[r.ID]
		if !ok {
			results[i].Result = "网易云上找不到这首歌"
			if a.lmatch.unchecked[r.ID] {
				results[i].Result = "这一批没能向网易云核对（网络问题），稍后重新导入即可"
			}
			continue
		}
		results[i].SongTitle, results[i].SongArtist = song.Name, song.ArtistNames()
		results[i].SongSeconds = int((song.Duration + 500) / 1000)
		if d := max(song.Duration-it.Track.Duration, it.Track.Duration-song.Duration); it.Track.Duration > 0 && song.Duration > 0 && d > importSlack {
			results[i].Result = fmt.Sprintf("时长相差 %d 秒，不像同一首", (d+500)/1000)
			continue
		}
		e, had := a.lmatch.found[it.Path]
		if _, kept := before[it.Path]; !kept {
			if had {
				was := e
				before[it.Path] = &was
			} else {
				before[it.Path] = nil
			}
		}
		switch {
		case !fresh[it.Path]:
			// The table says it anew: what an earlier one said goes.
			fresh[it.Path] = true
			e = localMatchEntry{ID: r.ID, Size: it.Size, At: now, By: matchByTable, Song: infoOf(song)}
		case e.ID != r.ID && !containsID(e.Also, r.ID):
			e.Also = append(e.Also, r.ID)
		}
		a.lmatch.found[it.Path] = e
		results[i].Result = "已采用"
		if it.Track.Duration <= 0 {
			results[i].Result = "已采用（文件时长未知，没有核对）"
		}
		taken++
	}
	if taken > 0 {
		if err := a.saveLocalMatches(); err != nil {
			// Not kept, not taken: as it was, to try again (fork).
			for path, was := range before {
				if was == nil {
					delete(a.lmatch.found, path)
				} else {
					a.lmatch.found[path] = *was
				}
			}
			for i := range results {
				if strings.HasPrefix(results[i].Result, "已采用") {
					results[i].Result = "核对通过，但保存失败，没有采用"
				}
			}
			netease.DiagNote("MATCH table: saving failed: %v", err)
			a.say("match-table", "匹配表核对通过，但无法保存匹配结果，没有导入；请检查用户数据文件夹后再试")
			return 0
		}
		a.refreshLocalTracks()
	}
	return taken
}

func containsID(ids []int64, id int64) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

// clearTableMatches forgets what the listener's tables said.
func (a *app) clearTableMatches() {
	a.loadLocalMatches()
	n := 0
	cleared := map[string]localMatchEntry{}
	for path, e := range a.lmatch.found {
		if e.By == matchByTable {
			cleared[path] = e
			delete(a.lmatch.found, path)
			n++
		}
	}
	a.lmatch.clearedAt = time.Now().Unix()
	if n > 0 {
		if a.saveLocalMatches() != nil {
			// Not cleared on disk: not in the app either (fork).
			for path, e := range cleared {
				a.lmatch.found[path] = e
			}
			a.say("match-table", "无法保存，导入的匹配没有清除")
			return
		}
		a.refreshLocalTracks()
	}
	a.lmatch.imported = ""
	a.say("match-table", fmt.Sprintf("已清除 %d 个文件的导入匹配", n))
}

// tableMatches is how many files of the local music a table gave a song
// that they still are: not those changed since, or gone (fork, after the
// review of build-21: those were counted too).
func (a *app) tableMatches() int {
	n, _, _ := a.tableMatchCounts()
	return n
}

// tableMatchCounts are the table's matches that hold, those of files
// changed since, and those of files not in the local music now.
func (a *app) tableMatchCounts() (held, changed, gone int) {
	a.loadLocalMatches()
	sizes := make(map[string]int64, len(a.lib.items))
	for _, it := range a.lib.items {
		sizes[it.Path] = it.Size
	}
	for path, e := range a.lmatch.found {
		if e.By != matchByTable {
			continue
		}
		size, ok := sizes[path]
		switch {
		case !ok:
			gone++
		case e.ID <= 0 || size > 0 && e.Size > 0 && e.Size != size:
			changed++
		default:
			held++
		}
	}
	return held, changed, gone
}

// matchTableRow is 导入匹配表's row, under 本地音乐.
func (a *app) matchTableRow(k *settingsKit) {
	desc := "导入一个写明“哪个文件是哪首歌”的表格，用来配对 Cloudy 自己认不出的文件（例如从 QQ 音乐等其他地方下载的歌）。先在“导出我的数据”里导出本地歌曲列表和歌单匹配情况，交给 AI 或自己填好“歌曲ID”再导入；每一行都会先向网易云核对，时长对不上的不会采用"
	if a.lmatch.importing {
		k.stateRow("导入匹配表", "正在核对…", func() {})
		return
	}
	n := a.tableMatches()
	if _, changed, gone := a.tableMatchCounts(); n == 0 && changed+gone == 0 {
		k.row("导入匹配表", desc, func() {
			if k.button("match-table", "导入…", nil, false, false).Clicked() {
				a.importMatchTable()
			}
		})
		return
	}
	shown := fmt.Sprintf("已导入 %d 个文件", n)
	if _, changed, gone := a.tableMatchCounts(); changed+gone > 0 {
		shown += fmt.Sprintf("（另有 %d 个文件已改变、%d 个找不到，导入的匹配不再生效）", changed, gone)
	}
	r := settingRow{label: "导入匹配表", desc: shown, keep: true, tip: desc}
	if a.lmatch.imported != "" {
		r.desc = shown + "，" + a.lmatch.imported
	}
	k.rowOf(r, func() {
		k.menu("match-table", "导入匹配表", "导入…", []string{"导入新的表格…", "清除导入的匹配"}, func(i int) {
			if i == 0 {
				a.importMatchTable()
			} else {
				a.clearTableMatches()
			}
		})
	})
}
