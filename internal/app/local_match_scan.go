package app

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/songmatch"
)

// 匹配本地音乐, as NetEase's client has it: the files of the local music that
// say no NetEase song (no tags, or converted from NCM) are each sent once to
// NetEase's matching, and the song it finds, checked against the file, is
// kept. The file then plays for that song by its ID, however its name is
// written (localFileFor).

// localMatchEntry is what matching found a file to be. ID 0 is a file
// NetEase found nothing for, or nothing the file agrees with.
type localMatchEntry struct {
	ID   int64 `json:"id"`
	Size int64 `json:"size,omitempty"` // the file's then: one changed since is matched again
	At   int64 `json:"at,omitempty"`
	// By is "table" for a match the listener imported (导入匹配表), which
	// matching leaves alone, and which a file with a song in its tags has
	// too: a version of it in a playlist under another ID. Also are the
	// further songs the table gave the file, other versions of it.
	By   string  `json:"by,omitempty"`
	Also []int64 `json:"also,omitempty"`
	// Song is what NetEase says of ID, for the file to show what its tags
	// lack, as its cover (local_info.go).
	Song *matchedInfo `json:"song,omitempty"`
}

// By of a match the listener made: imported from a table, chosen by hand
// (匹配歌曲信息), or taken back (还原歌曲信息, ID 0). Matching leaves them
// alone.
const (
	matchByTable = "table"
	matchByHand  = "hand"
	matchUndone  = "undone"
)

type localMatchState struct {
	loaded  bool
	found   map[string]localMatchEntry // by the file's path
	running bool
	done    int
	all     int
	hits    int
	cancel  context.CancelFunc
	last    string // how the last run ended, for the listener
	// waiting is till when the run waits, NetEase having said it asks too
	// often (fork).
	waiting time.Time
	// importing is a match table being checked (local_tables.go), and
	// imported how the last one went.
	importing bool
	imported  string
	// importAt is when the table being checked was sent to be (Unix
	// seconds): what the listener did of a file since, by hand, stays
	// (fork). unchecked are its songs NetEase could not be asked of, a
	// batch failing, to tell from those it does not have. clearedAt is when
	// the tables' matches were last cleared.
	importAt  int64
	unchecked map[int64]bool
	clearedAt int64
	// filled says NetEase was asked what it says of the songs matched
	// before that was kept (fillMatchInfo).
	filled bool
}

// matchLocal is NetEase's matching, which tests swap.
var matchLocal = netease.MatchLocal

// findSong searches NetEase for a song by its name (songmatch), where
// matchLocal found none (fork).
var findSong = func(ctx context.Context, q songmatch.Query) (songmatch.Match, error) {
	return songmatch.Find(ctx, q, netease.Search, netease.SongDetails)
}

// localMatchFile is where the matches are kept; "" for nowhere, as in
// tests.
var localMatchFile = func() string {
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "local-matches.json")
}

func (a *app) loadLocalMatches() {
	if a.lmatch.loaded {
		return
	}
	a.lmatch.loaded = true
	a.lmatch.found = map[string]localMatchEntry{}
	if path := localMatchFile(); path != "" {
		if b, err := os.ReadFile(path); err == nil {
			if err := json.Unmarshal(b, &a.lmatch.found); err != nil {
				// Unreadable: kept aside as it is, not written over by the
				// next save (fork).
				a.lmatch.found = map[string]localMatchEntry{}
				aside := path + ".broken-" + time.Now().Format("20060102-150405")
				os.WriteFile(aside, b, 0o644)
				netease.DiagNote("MATCH %s unreadable, kept as %s: %v", filepath.Base(path), filepath.Base(aside), err)
			}
		}
	}
	if a.lmatch.found == nil {
		a.lmatch.found = map[string]localMatchEntry{} // the file said null
	}
}

// saveLocalMatches writes the matches; the error is that of writing them
// (fork: it went unsaid, and what had not been kept was said taken).
func (a *app) saveLocalMatches() error {
	path := localMatchFile()
	if path == "" {
		return nil
	}
	b, err := json.Marshal(a.lmatch.found)
	if err == nil {
		err = writeFileAtomic(path, b, 0o644)
	}
	if err != nil {
		netease.DiagNote("MATCH saving %s: %v", filepath.Base(path), err)
	}
	return err
}

// localMatchFor is the NetEase song matching found the file at path, of
// size bytes, to be; 0 for none.
func (a *app) localMatchFor(path string, size int64) int64 {
	if e, ok := a.localMatchOf(path, size); ok {
		return e.ID
	}
	return 0
}

// localMatchOf is what was found of the file at path, of size bytes: false
// for nothing, or nothing it still is.
func (a *app) localMatchOf(path string, size int64) (localMatchEntry, bool) {
	a.loadLocalMatches()
	e, ok := a.lmatch.found[path]
	if !ok || e.ID <= 0 || size > 0 && e.Size > 0 && e.Size != size {
		return localMatchEntry{}, false
	}
	return e, true
}

// startLocalMatch matches the files of the local music that say no song:
// the ones not tried before, or with again, all of them.
func (a *app) startLocalMatch(again bool) {
	if a.lmatch.running {
		return
	}
	if a.profile == nil {
		a.say("local-match", "先登录网易云账号，再匹配本地音乐")
		return
	}
	a.loadLocalMatches()
	var todo []download.Item
	for _, it := range a.lib.items {
		if it.Track.ID > 0 || it.Path == "" {
			continue // its tags say its song
		}
		e, ok := a.lmatch.found[it.Path]
		if ok && e.By != "" {
			continue // the listener said which song it is, or that it is none
		}
		if ok && !again && (e.Size == 0 || it.Size == 0 || e.Size == it.Size) {
			continue
		}
		todo = append(todo, it)
	}
	if len(todo) == 0 {
		a.lmatch.last = "没有要匹配的文件"
		a.say("local-match", "本地音乐里没有要匹配的文件")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.lmatch.running, a.lmatch.cancel = true, cancel
	a.lmatch.done, a.lmatch.all, a.lmatch.hits = 0, len(todo), 0
	gen := a.accountGen
	go func() {
		limited := false // NetEase said too often, and went on saying it
		for i := 0; i < len(todo); i++ {
			it := todo[i]
			if ctx.Err() != nil {
				break
			}
			song, asked, held := matchPaced(ctx, it, func(d time.Duration) {
				a.post(func() { a.lmatch.waiting = time.Now().Add(d) })
			})
			a.post(func() { a.lmatch.waiting = time.Time{} })
			if held {
				limited = true
				break
			}
			a.post(func() {
				a.lmatch.done = i + 1
				if !asked || gen != a.accountGen {
					return // the network failed: tried again next time
				}
				if a.lmatch.found[it.Path].By != "" {
					return // the listener said, while it was asked
				}
				e := localMatchEntry{Size: it.Size, At: time.Now().Unix()}
				if song != nil {
					e.ID, e.Song = song.ID, infoOf(*song)
				}
				a.lmatch.found[it.Path] = e
				if e.ID > 0 {
					a.lmatch.hits++
					if a.lmatch.hits%20 == 0 {
						a.refreshLocalTracks() // the list catches up as it goes
					}
				}
			})
			select {
			case <-ctx.Done():
			case <-time.After(250 * time.Millisecond):
			}
		}
		a.post(func() {
			stopped := ctx.Err() != nil
			cancel()
			a.lmatch.running, a.lmatch.cancel, a.lmatch.waiting = false, nil, time.Time{}
			a.saveLocalMatches()
			a.refreshLocalTracks()
			left := a.lmatch.all - a.lmatch.done
			a.lmatch.last = fmt.Sprintf("匹配到 %d 首", a.lmatch.hits)
			msg := fmt.Sprintf("本地音乐匹配完成：%d 个文件中匹配到 %d 首", a.lmatch.done, a.lmatch.hits)
			switch {
			case limited:
				a.lmatch.last = fmt.Sprintf("网易云提示操作频繁，已暂停；匹配到 %d 首，%d 个待继续", a.lmatch.hits, left)
				msg = fmt.Sprintf("网易云提示操作频繁，已暂停：完成 %d 个（匹配到 %d 首），还有 %d 个没试，过一阵选「匹配新加的文件」会接着匹配", a.lmatch.done, a.lmatch.hits, left)
			case stopped:
				a.lmatch.last = fmt.Sprintf("已停止，匹配到 %d 首", a.lmatch.hits)
				msg = fmt.Sprintf("已停止：完成 %d 个（匹配到 %d 首），还有 %d 个没试", a.lmatch.done, a.lmatch.hits, left)
			}
			a.say("local-match", msg)
			a.redraw()
		})
	}()
}

func (a *app) stopLocalMatch() {
	if a.lmatch.cancel != nil {
		a.lmatch.cancel()
	}
}

// matchOneLocal asks NetEase which song it is. asked is false when NetEase
// could not be asked, or not to the end, as when it was stopped: then
// nothing is learnt.
func matchOneLocal(ctx context.Context, it download.Item) (song *netease.Track, asked bool) {
	song, asked, _ = matchOneLocalErr(ctx, it)
	return song, asked
}

// matchBackoff are the waits, one after another, when NetEase says the
// matching asks too often.
var matchBackoff = []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute}

// searchPace is how long apart the searches of matching go, at least, for
// NetEase not to find them too often (the user's log, 12 月 11 日: 21
// refused in a row).
var searchPace = 1200 * time.Millisecond

var lastSearch time.Time // of matching's goroutine alone

// rateLimited is whether err is NetEase saying it is asked too often.
func rateLimited(err error) bool {
	var r *netease.RefusedError
	return errors.As(err, &r) && (r.Code == 405 || strings.Contains(r.Msg, "频繁"))
}

// matchPaced is matchOneLocal, NetEase saying it is asked too often waited
// for: a while, longer each time, and the file asked again (fork, after the
// review of build-21: a run had gone on asking, refused each time). held is
// it still saying so past the last wait: the run stops there, the files
// left, this one too, for the next run to go on with. waiting is told of
// each wait as it starts.
func matchPaced(ctx context.Context, it download.Item, waiting func(time.Duration)) (song *netease.Track, asked, held bool) {
	song, asked, err := matchOneLocalErr(ctx, it)
	for _, d := range matchBackoff {
		if !rateLimited(err) || ctx.Err() != nil {
			break
		}
		netease.DiagNote("MATCH NetEase says too often: waiting %v", d)
		if waiting != nil {
			waiting(d)
		}
		select {
		case <-ctx.Done():
			return nil, false, false
		case <-time.After(d):
		}
		song, asked, err = matchOneLocalErr(ctx, it)
	}
	if rateLimited(err) {
		return nil, false, true
	}
	return song, asked, false
}

// matchOneLocalErr is matchOneLocal, with why it could not ask.
func matchOneLocalErr(ctx context.Context, it download.Item) (song *netease.Track, asked bool, err error) {
	tr := it.Track
	sum := ""
	if f, err := os.Open(it.Path); err == nil {
		h := md5.New()
		if _, err := io.Copy(h, f); err == nil {
			sum = hex.EncodeToString(h.Sum(nil))
		}
		f.Close()
	}
	// Each way its name may be read, the likeliest first: a name from the
	// file's name may be either way round (local_names.go).
	for i, r := range nameReadings(it) {
		if i == 3 || ctx.Err() != nil {
			break
		}
		artists := r.artist
		if i == 0 {
			names := make([]string, 0, len(tr.Artists))
			for _, ar := range tr.Artists {
				if ar.Name != "未知歌手" {
					names = append(names, ar.Name)
				}
			}
			artists = strings.Join(names, "/")
		}
		cand, err := matchLocal(ctx, r.title, tr.Album.Name, artists, float64(tr.Duration)/1000, sum)
		if err != nil {
			netease.DiagNote("MATCH %s: %v", filepath.Base(it.Path), err)
			return nil, false, err
		}
		read := tr
		read.Name, read.Artists = r.title, nil
		if r.artist != "" {
			read.Artists = []netease.Artist{{Name: r.artist}}
		}
		if i == 0 {
			read.Artists = tr.Artists
		}
		if cand != nil && cand.ID > 0 && localMatchAgrees(read, *cand) {
			return cand, true, nil
		}
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err() // stopped before it was all asked
	}
	// Not matched: searched for by its name, the two likeliest readings
	// of it, and taken only where songmatch is sure (its title and an
	// artist agree, no other artist close) and it runs as long, to 5
	// seconds (fork, the user's choice: the client's match first).
	for i, r := range nameReadings(it) {
		if i == 2 || ctx.Err() != nil {
			break
		}
		if r.artist == "" {
			continue // never sure without an artist
		}
		if wait := searchPace - time.Since(lastSearch); wait > 0 {
			select {
			case <-ctx.Done():
				return nil, false, ctx.Err()
			case <-time.After(wait):
			}
		}
		lastSearch = time.Now()
		m, err := findSong(ctx, songmatch.Query{Title: r.title, Artist: r.artist, Duration: time.Duration(tr.Duration) * time.Millisecond})
		if err != nil {
			netease.DiagNote("MATCH %s: search: %v", filepath.Base(it.Path), err)
			return nil, false, err // asked again another time
		}
		if m.Confidence != songmatch.Sure || m.Track == nil || m.Track.ID <= 0 {
			continue
		}
		if tr.Duration > 0 && m.Track.Duration > 0 && max(tr.Duration-m.Track.Duration, m.Track.Duration-tr.Duration) > 5000 {
			continue
		}
		netease.DiagNote("MATCH %s: found by search: %d %s", filepath.Base(it.Path), m.Track.ID, m.Track.Name)
		song := *m.Track
		return &song, true, nil
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	return nil, true, nil
}

// localMatchAgrees is whether NetEase's song is the file's: as long, to 3
// seconds, and with its title or its first artist.
func localMatchAgrees(file, song netease.Track) bool {
	if file.Duration > 0 && song.Duration > 0 && max(file.Duration-song.Duration, song.Duration-file.Duration) > 3000 {
		return false
	}
	for _, ft := range localTitles(file.Name) {
		for _, st := range localTitles(song.Name) {
			if f := localFold(ft); f != "" && f == localFold(st) {
				return true
			}
		}
	}
	if len(file.Artists) == 0 || len(song.Artists) == 0 {
		return false
	}
	want := localFold(song.Artists[0].Name)
	for _, name := range localArtistNames(file.Artists[0].Name) {
		if f := localFold(name); f != "" && f == want {
			return true
		}
	}
	return false
}

// localMatchRow is 匹配本地音乐's row, under 本地音乐.
func (a *app) localMatchRow(k *settingsKit) {
	desc := "像网易云客户端的「匹配音乐」：把本地音乐里认不出是哪首歌的文件（没有标签的、由 NCM 转出的）发给网易云识别一次并记住，之后歌单里的这些歌直接用本地文件播放。只发送歌名、歌手、专辑、时长和文件的 MD5"
	if a.lmatch.running {
		shown := fmt.Sprintf("匹配中 %d/%d", a.lmatch.done, a.lmatch.all)
		if time.Now().Before(a.lmatch.waiting) {
			shown += "，网易云提示操作频繁，稍等片刻后自动继续"
		}
		k.rowOf(settingRow{label: "匹配本地音乐", desc: shown, keep: true, tip: desc}, func() {
			if k.button("local-match-stop", "停止", nil, false, true).Clicked() {
				a.stopLocalMatch()
			}
		})
		return
	}
	shown := a.lmatch.last
	if shown == "" {
		shown = "开始匹配"
	}
	k.row("匹配本地音乐", desc, func() {
		k.menu("local-match", "匹配本地音乐", shown, []string{"匹配新加的文件", "全部重新匹配"}, func(i int) {
			a.startLocalMatch(i == 1)
		})
	})
}
