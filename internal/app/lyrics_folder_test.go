package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
)

// Lyrics a file of the local music showed are saved in the lyrics folder,
// named as the file, and read back from there; a file with an .lrc of its
// own beside it has nothing saved.
func TestLyricsSavedInFolder(t *testing.T) {
	defer func() { player.LyricsFolder, player.LyricsShown, player.LyricsNameShared = nil, nil, nil }()
	music, folder := t.TempDir(), t.TempDir()
	song := filepath.Join(music, "色彩 - 坂本真綾.mp3")
	own := filepath.Join(music, "own.mp3")
	for _, p := range []string{song, own, strings.TrimSuffix(own, ".mp3") + ".lrc"} {
		os.WriteFile(p, []byte("x"), 0o644)
	}
	a := newTestApp()
	a.settings.LyricsFolder = folder
	a.useLyricsFolder()
	a.lib.items = []download.Item{{Track: netease.Track{ID: -1}, Path: song}, {Track: netease.Track{ID: -2}, Path: own}}
	lines := []lyrics.Line{{At: time.Second, Text: "一行", Translation: "a line"}, {At: 3 * time.Second, Text: "二行"}}
	tr := netease.Track{ID: 30284543, Name: "色彩", LocalPath: song, Duration: 273000}
	a.saveShownLyrics(tr, lines)
	a.saveShownLyrics(netease.Track{ID: -2, LocalPath: own, Duration: 5000}, lines)
	saved := player.SavedLyricsPath(song)
	var b []byte
	for i := 0; i < 100; i++ {
		if b, _ = os.ReadFile(saved); len(b) > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(string(b), "一行") || !strings.Contains(string(b), "a line") {
		t.Fatalf("saved: %q", b)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(player.SavedLyricsPath(own)); err == nil {
		t.Error("saved lyrics of a file with its own .lrc")
	}
	if got, _ := player.FetchLyrics(netease.Track{ID: -1, LocalPath: song}, nil); len(got) < 2 || got[0].Text != "一行" {
		t.Errorf("read back: %+v", got)
	}
}

// A cover taken out of a file is taken out again when its image is gone, or
// is not in the cover folder; one at NetEase, or of the listener's own, not.
func TestCoverGone(t *testing.T) {
	there := filepath.Join(t.TempDir(), "c.jpg")
	os.WriteFile(there, []byte("x"), 0o644)
	cover := func(pic string) netease.Track { return netease.Track{Album: netease.Album{PicURL: pic}} }
	dir := filepath.Dir(there)
	if coverGone(cover(""), dir) || coverGone(cover("https://p1.music.126.net/x.jpg"), dir) || coverGone(cover(there), dir) {
		t.Error("a cover that is there")
	}
	if !coverGone(cover(filepath.Join(dir, "gone.jpg")), dir) {
		t.Error("a cover that is gone")
	}
	if !coverGone(cover(there), t.TempDir()) {
		t.Error("a cover in another folder than the cover folder")
	}
	if own := filepath.Join(t.TempDir(), "own-covers", "x.jpg"); coverGone(cover(own), dir) {
		t.Error("a cover of the listener's own")
	}
}

// The folders of the version before, beside the downloads folder, move into
// it: whole, or file by file into one there already, nothing overwritten.
func TestMoveFolderInto(t *testing.T) {
	root := t.TempDir()
	old, dir := filepath.Join(root, "Cloudy 歌词"), filepath.Join(root, "下载", "Cloudy 歌词")
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "a.lrc"), []byte("old a"), 0o644)
	moveFolderInto(old, dir)
	if b, _ := os.ReadFile(filepath.Join(dir, "a.lrc")); string(b) != "old a" {
		t.Fatalf("renamed: %q", b)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the old folder is still there")
	}
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "a.lrc"), []byte("older a"), 0o644)
	os.WriteFile(filepath.Join(old, "b.lrc"), []byte("b"), 0o644)
	moveFolderInto(old, dir)
	if a, _ := os.ReadFile(filepath.Join(dir, "a.lrc")); string(a) != "old a" {
		t.Errorf("overwritten: %q", a)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "b.lrc")); string(b) != "b" {
		t.Errorf("not moved: %q", b)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the old folder is still there, emptied")
	}
}

// Lyrics saved under a file's name alone, by a build before, are read for
// it while no other file of the local music has its name; two files of one
// name, in two albums, read none of them, and save their own apart (fork).
func TestLegacyLyricsOnlyForAOneName(t *testing.T) {
	defer func() { player.LyricsFolder, player.LyricsShown, player.LyricsNameShared = nil, nil, nil }()
	music, folder := t.TempDir(), t.TempDir()
	a := newTestApp()
	a.settings.LyricsFolder = folder
	a.useLyricsFolder()
	one := filepath.Join(music, "A", "01.mp3")
	other := filepath.Join(music, "B", "01.flac")
	os.WriteFile(filepath.Join(folder, "01.lrc"), []byte("[00:01.00]old words\n[00:03.00]more\n"), 0o644)
	noteLyricsNames([]download.Item{{Path: one}})
	if got, _ := player.FetchLyrics(netease.Track{ID: -1, LocalPath: one}, nil); len(got) == 0 || got[0].Text != "old words" {
		t.Errorf("the one file of the name: %+v", got)
	}
	noteLyricsNames([]download.Item{{Path: one}, {Path: other}})
	if got, _ := player.FetchLyrics(netease.Track{ID: -2, LocalPath: other}, nil); len(got) > 0 {
		t.Errorf("another file of the name took them: %+v", got)
	}
	if player.SavedLyricsPath(one) == player.SavedLyricsPath(other) {
		t.Error("two files of one name save to one place")
	}
}

// A file matched again while its lyrics loaded keeps none of what it was:
// the late lyrics of the song before are not saved; and lyrics saved of a
// song the file no longer is give way to those of what it is now (fork,
// after the review of build-26).
func TestLyricsSavedOfTheFileItIsNow(t *testing.T) {
	defer func() { player.LyricsFolder, player.LyricsShown, player.LyricsNameShared = nil, nil, nil }()
	song := filepath.Join(t.TempDir(), "demo.mp3")
	os.WriteFile(song, []byte("demo"), 0o644)
	a := newTestApp()
	a.settings.LyricsFolder = t.TempDir()
	a.useLyricsFolder()
	a.lib.items = []download.Item{{Track: netease.Track{ID: -1}, Path: song, Size: 4}}
	a.lmatch.loaded = true
	a.lmatch.found = map[string]localMatchEntry{song: {ID: 8, Size: 4, By: matchByHand}}
	saved := player.SavedLyricsPath(song)
	wait := func(want string) string {
		t.Helper()
		var b []byte
		for i := 0; i < 50; i++ {
			if b, _ = os.ReadFile(saved); strings.Contains(string(b), want) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		return string(b)
	}
	line := func(text string) []lyrics.Line {
		return []lyrics.Line{{At: time.Second, Text: text}, {At: 3 * time.Second, Text: "下一行"}}
	}

	a.saveShownLyrics(netease.Track{ID: 7, LocalPath: song, Duration: 5000}, line("七号的歌词"))
	time.Sleep(100 * time.Millisecond)
	if b, err := os.ReadFile(saved); err == nil {
		t.Fatalf("saved the lyrics of the song the file was: %q", b)
	}

	// Saved when the file was 7, by a build before this check.
	os.MkdirAll(filepath.Dir(saved), 0o755)
	os.WriteFile(saved, []byte("[ncm-id:7]\r\n[00:01.000]七号的歌词\r\n"), 0o644)
	a.saveShownLyrics(netease.Track{ID: 8, LocalPath: song, Duration: 5000}, line("八号的歌词"))
	if b := wait("八号"); !strings.Contains(b, "[ncm-id:8]") || strings.Contains(b, "七号") {
		t.Fatalf("saved: %q", b)
	}
	offline := func(int64) (netease.LyricTexts, error) { return netease.LyricTexts{}, errors.New("offline") }
	if got, _ := player.FetchLyrics(netease.Track{ID: 8, LocalPath: song}, offline); len(got) == 0 || got[0].Text != "八号的歌词" {
		t.Errorf("read back offline: %+v", got)
	}

	// Lyrics the file has saved of what it is stay as they are.
	os.WriteFile(saved, []byte("[ncm-id:8]\r\n[00:01.000]改过的歌词\r\n"), 0o644)
	a.saveShownLyrics(netease.Track{ID: 8, LocalPath: song, Duration: 5000}, line("八号的歌词"))
	time.Sleep(100 * time.Millisecond)
	if b, _ := os.ReadFile(saved); !strings.Contains(string(b), "改过的歌词") {
		t.Errorf("lyrics of what the file is were written over: %q", b)
	}
}
