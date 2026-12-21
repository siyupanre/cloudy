package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/local"
	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
)

// The lyrics of the listener's own files (fork): NetEase's, for a file
// matched to its song, or found elsewhere, came over the network each time
// they played, and were kept nowhere. Now they are saved, as an .lrc named
// as the file, in a folder of the listener's choosing, outside the cache:
// to see, move, and play offline. A file with lyrics of its own, beside it
// or in it, or chosen by the listener, has nothing saved.

// lyricsFolderNow is the folder, for the player, off the main thread.
var lyricsFolderNow atomic.Pointer[string]

// lyricsNames counts the files of the local music by their names, for the
// player, off the main thread: lyrics saved under a name alone, by a build
// before, are a file's only while no other has its name (fork).
var lyricsNames atomic.Pointer[map[string]int]

// lyricsNameKey is the name of the file at path, as lyricsNames counts it.
func lyricsNameKey(path string) string {
	return strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
}

// noteLyricsNames counts the names of items, the local music.
func noteLyricsNames(items []download.Item) {
	m := make(map[string]int, len(items))
	for _, it := range items {
		m[lyricsNameKey(it.Path)]++
	}
	lyricsNames.Store(&m)
}

// lyricsFolder is where the lyrics of local files are saved.
func (a *app) lyricsFolder() string {
	if dir := strings.TrimSpace(a.settings.LyricsFolder); dir != "" {
		return dir
	}
	return filepath.Join(a.downloadFolder(), "Cloudy 歌词")
}

// useLyricsFolder has the player read lyrics saved in the folder, and tell
// what it showed, to save.
func (a *app) useLyricsFolder() {
	dir := a.lyricsFolder()
	lyricsFolderNow.Store(&dir)
	player.LyricsFolder = func() string {
		if p := lyricsFolderNow.Load(); p != nil {
			return *p
		}
		return ""
	}
	player.LyricsShown = func(t netease.Track, lines []lyrics.Line) {
		a.post(func() { a.saveShownLyrics(t, lines) })
	}
	player.LyricsNameShared = func(path string) bool {
		m := lyricsNames.Load()
		return m == nil || (*m)[lyricsNameKey(path)] > 1
	}
}

// savedLyricsTag marks the NetEase song lyrics saved of a file were of, as
// a line of the .lrc that players pass over: "[ncm-id:123]" (fork).
const savedLyricsTag = "[ncm-id:"

// savedLyricsID is the NetEase song the saved lyrics text was of, 0 for
// none said: saved by a build before, by the listener, or found by name.
func savedLyricsID(text string) int64 {
	i := strings.Index(text, savedLyricsTag)
	if i < 0 {
		return 0
	}
	rest := text[i+len(savedLyricsTag):]
	end := strings.IndexByte(rest, ']')
	if end < 0 {
		return 0
	}
	id, _ := strconv.ParseInt(strings.TrimSpace(rest[:end]), 10, 64)
	return id
}

// lyricsIDsOf are the NetEase songs the file it is now stands for: its own
// tags', what it was matched to, and the songs that play from it by ID.
func (a *app) lyricsIDsOf(it download.Item) map[int64]bool {
	ids := map[int64]bool{}
	if it.Track.ID > 0 {
		ids[it.Track.ID] = true
	}
	if id := a.localMatchFor(it.Path, it.Size); id > 0 {
		ids[id] = true
	}
	if idx, _ := a.localFiles.Load().(*localIndex); idx != nil {
		key := downloadPathKey(it.Path)
		for id, path := range idx.ids {
			if downloadPathKey(path) == key {
				ids[id] = true
			}
		}
	}
	return ids
}

// saveShownLyrics saves lines, what t showed, if t is a file of the local
// music with no lyrics of its own, and none are saved of it yet: or those
// saved are of a song the file no longer is, matched again since (fork,
// after the review of build-26).
func (a *app) saveShownLyrics(t netease.Track, lines []lyrics.Line) {
	if a.settings.LyricsNoSave {
		return
	}
	it, ok := a.libItem(t.LocalPath)
	if !ok {
		return
	}
	ids := a.lyricsIDsOf(it)
	if t.ID > 0 && len(ids) > 0 && !ids[t.ID] && downloadPathKey(a.localFileFor(t)) != downloadPathKey(t.LocalPath) {
		// The lyrics of what the file was: matched to another song while
		// they loaded. They are not the file's, to keep. (A file matched to
		// nothing says nothing against them.)
		return
	}
	path := player.SavedLyricsPath(t.LocalPath)
	if path == "" {
		return
	}
	go func() {
		if b, err := os.ReadFile(path); err == nil {
			// Saved before, or what showed: kept, unless saved of a song the
			// file is no longer (matched again) and these are of what it is.
			if was := savedLyricsID(string(b)); was <= 0 || ids[was] || t.ID <= 0 || !ids[t.ID] {
				return
			}
		} else if _, err := os.Stat(path); err == nil {
			return
		}
		beside := strings.TrimSuffix(t.LocalPath, filepath.Ext(t.LocalPath)) + ".lrc"
		if _, err := os.Stat(beside); err == nil {
			return
		}
		if player.OwnLyrics != nil && len(player.OwnLyrics(t)) > 0 {
			return
		}
		if local.LyricsOf(t.LocalPath) != "" {
			return
		}
		text, err := lyricsFileText(lines, "lrc", true, time.Duration(t.Duration)*time.Millisecond)
		if err != nil || strings.TrimSpace(text) == "" {
			return
		}
		if t.ID > 0 {
			text = savedLyricsTag + strconv.FormatInt(t.ID, 10) + "]\r\n" + text
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return
		}
		if err := writeFileAtomic(path, []byte(text), 0o644); err != nil {
			netease.DiagNote("LYRICS save %s: %v", filepath.Base(path), err)
		}
	}()
}

// setLyricsFolder keeps dir, "" for the default, as the lyrics folder. The
// player's hooks stay as useLyricsFolder set them at launch, read off the
// main thread: only the folder they read changes (fork, after the review
// of build-26, which caught the hooks set again under a save in progress).
func (a *app) setLyricsFolder(dir string) {
	a.settings.LyricsFolder = dir
	a.changed()
	now := a.lyricsFolder()
	lyricsFolderNow.Store(&now)
}

func (a *app) pickLyricsFolder() {
	start := a.lyricsFolder()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.win,
			Title:             "选择歌词文件夹",
			DefaultPath:       start,
			ButtonLabel:       "选择",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 || paths[0] == "" {
			return
		}
		a.post(func() {
			a.setLyricsFolder(paths[0])
			a.toast = "以后的歌词会保存到新文件夹；已保存的请自己移过去"
		})
	}()
}

func (a *app) openLyricsFolder() {
	dir := a.lyricsFolder()
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		err = mygo.Shell.OpenPath(dir)
	}
	if err != nil {
		a.say("lyrics-folder", "无法打开歌词文件夹")
	}
}

// lyricsFolderRows are the rows of the lyrics folder, under 本地音乐.
func (a *app) lyricsFolderRows(k *settingsKit) {
	on := !a.settings.LyricsNoSave
	k.row("保存本地歌曲的歌词", "本地文件自己没有歌词时，播放时从网易云（匹配过的歌）或其他地方找到的歌词，自动另存为同名 .lrc 文件；下次播放直接读取，没网也能显示", func() {
		k.toggle("lyrics-save", "保存本地歌曲的歌词", &on, false, func() { a.settings.LyricsNoSave = !on })
	})
	folder := a.lyricsFolder()
	actions := []string{"在资源管理器中打开", "更改位置…"}
	if a.settings.LyricsFolder != "" {
		actions = append(actions, "恢复默认位置")
	}
	k.row("歌词文件夹", "歌词文件夹："+folder+"\n不在缓存里，清理缓存不会删除；文件名和歌曲文件相同，可以自己查看、修改和移动", func() {
		k.menu("lyrics-folder", "歌词文件夹", shortPath(folder), actions, func(i int) {
			switch i {
			case 0:
				a.openLyricsFolder()
			case 1:
				a.pickLyricsFolder()
			default:
				a.setLyricsFolder("")
			}
		})
	})
}
