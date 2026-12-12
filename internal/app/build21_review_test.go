package app

import (
	"context"
	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/export"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
	"netease-music-mygo/internal/songmatch"
	"os"
	"path/filepath"
	"testing"
)

// Two different lyrics with the same name must both survive a folder migration.
func TestReviewMigrationConflict(t *testing.T) {
	root := t.TempDir()
	old, dir := filepath.Join(root, "Cloudy 歌词"), filepath.Join(root, "downloads", "Cloudy 歌词")
	for d, s := range map[string]string{old: "my edited lyrics", dir: "different lyrics"} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "song.lrc"), []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	moveFolderInto(old, dir)
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if !d.IsDir() {
			b, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			seen[string(b)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !seen["my edited lyrics"] || !seen["different lyrics"] {
		t.Errorf("surviving contents: %v", seen)
	}
}

// Reordering or removing files while a table is checked must not change its target.
func TestReviewTableAfterLibraryChange(t *testing.T) {
	for _, change := range []string{"reorder", "remove"} {
		t.Run(change, func(t *testing.T) {
			a := newTestApp()
			a.lmatch.loaded = true
			a.lmatch.found = map[string]localMatchEntry{}
			a.lib.items = []download.Item{{Path: "other.flac", Track: netease.Track{ID: -1, Duration: 200000}}, {Path: "wanted.flac", Track: netease.Track{ID: -2, Duration: 200000}}}
			rows := []export.MatchRow{{Path: "wanted.flac", ID: 77}}
			items := []int{1}
			if change == "remove" {
				a.lib.items = a.lib.items[:1]
			} else {
				a.lib.items[0], a.lib.items[1] = a.lib.items[1], a.lib.items[0]
			}
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic on changed library: %v", r)
				}
			}()
			n := a.takeMatchRows(rows, items, map[int64]netease.Track{77: {ID: 77, Name: "wanted", Duration: 200000}}, make([]export.MatchResult, 1))
			if v := a.lmatch.found["other.flac"]; v.ID != 0 {
				t.Errorf("other.flac was assigned %d; expected wanted.flac or a rejected row", v.ID)
			}
			if change == "remove" && n != 0 {
				t.Error("missing file accepted")
			}
		})
	}
}

// A second album's track with the same basename must not display the first one's lyrics.
func TestReviewLyricCollision(t *testing.T) {
	dir := t.TempDir()
	prev := player.LyricsFolder
	defer func() { player.LyricsFolder = prev }()
	player.LyricsFolder = func() string { return dir }
	p := filepath.Join(dir, "albumA", "01.mp3")
	q := filepath.Join(dir, "albumB", "01.flac")
	if err := os.WriteFile(player.SavedLyricsPath(p), []byte("[00:01.00]first album\n[00:03.00]only A\n"), 0644); err != nil {
		t.Fatal(err)
	}
	lines, _ := player.FetchLyrics(netease.Track{ID: -2, LocalPath: q}, nil)
	if len(lines) > 0 && lines[0].Text == "first album" {
		t.Errorf("album B got album A lyrics: %q", lines[0].Text)
	}
}

// A match that could not be persisted must not be counted as successfully imported.
func TestReviewFailedMatchSave(t *testing.T) {
	a := newTestApp()
	old := localMatchFile
	defer func() { localMatchFile = old }()
	root := t.TempDir()
	localMatchFile = func() string { return root }
	a.loadLocalMatches()
	a.lib.items = []download.Item{{Path: "a.flac", Track: netease.Track{ID: -1, Duration: 200000}}}
	result := make([]export.MatchResult, 1)
	n := a.takeMatchRows([]export.MatchRow{{Path: "a.flac", ID: 1}}, []int{0}, map[int64]netease.Track{1: {ID: 1, Duration: 200000}}, result)
	a.lmatch.loaded = false
	a.loadLocalMatches()
	if n > 0 && a.lmatch.found["a.flac"].ID != 1 {
		t.Errorf("reported %d accepted (%s), absent after reload", n, result[0].Result)
	}
}

// A middle duration must not join two files separated by more than the stated threshold.
func TestReviewDubiousDuplicateChain(t *testing.T) {
	var items []download.Item
	for i, ms := range []int64{180000, 240000, 300000} {
		items = append(items, download.Item{Path: []string{"a.mp3", "b.mp3", "c.mp3"}[i], Track: netease.Track{Name: "Same", Artists: []netease.Artist{{Name: "Artist"}}, Duration: ms}})
	}
	groups := findLocalDuplicates(items, func(download.Item) int64 { return 0 })
	for _, g := range groups {
		if len(g.items) == 3 {
			t.Errorf("3:00 and 5:00 grouped via 4:00")
		}
	}
}

// A real save followed by a fresh app instance must recover both IDs.
func TestReviewPersistControl(t *testing.T) {
	prev := localMatchFile
	defer func() { localMatchFile = prev }()
	path := filepath.Join(t.TempDir(), "local-matches.json")
	a := newTestApp()
	localMatchFile = func() string { return path }
	a.loadLocalMatches()
	a.lib.items = []download.Item{{Path: "a.flac", Size: 300, Track: netease.Track{ID: -1, Duration: 200000}}}
	n := a.takeMatchRows([]export.MatchRow{{Path: "a.flac", ID: 1}, {Path: "a.flac", ID: 2}}, []int{0, 0}, map[int64]netease.Track{1: {ID: 1, Duration: 200000}, 2: {ID: 2, Duration: 200000}}, make([]export.MatchResult, 2))
	b := newTestApp()
	localMatchFile = func() string { return path }
	e, ok := b.localMatchOf("a.flac", 300)
	if n != 2 || !ok || e.ID != 1 || len(e.Also) != 1 || e.Also[0] != 2 {
		t.Errorf("round trip: %+v", e)
	}
}

// The current item size invalidates a table match, but the displayed count includes it.
func TestReviewStaleTableCount(t *testing.T) {
	a := newTestApp()
	a.lmatch.loaded = true
	a.lmatch.found = map[string]localMatchEntry{"one.mp3": {ID: 23, By: matchByTable, Size: 300}}
	a.lib.items = []download.Item{{Path: "one.mp3", Size: 200, Track: netease.Track{ID: -1}}}
	a.noteLocalFiles()
	if a.localMatchFor("one.mp3", 200) == 0 && a.tableMatches() != 0 {
		t.Errorf("shows %d imported, zero active", a.tableMatches())
	}
}

// Cancellation after the first lookup must not be cached as a confirmed miss.
func TestReviewCancelledMatch(t *testing.T) {
	old := matchLocal
	defer func() { matchLocal = old }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	matchLocal = func(context.Context, string, string, string, float64, string) (*netease.Track, error) {
		cancel()
		return nil, nil
	}
	_, asked := matchOneLocal(ctx, download.Item{Path: filepath.Join(t.TempDir(), "sample.mp3"), Track: netease.Track{Name: "sample", Artists: []netease.Artist{{Name: "artist"}}}})
	if asked {
		t.Error("incomplete match reported as a completed miss")
	}
}

// A sure result that meets the time limit is accepted, an uncertain or longer one is rejected.
func TestReviewSearchFallbackControl(t *testing.T) {
	oldM, oldF := matchLocal, findSong
	defer func() { matchLocal, findSong = oldM, oldF }()
	matchLocal = func(context.Context, string, string, string, float64, string) (*netease.Track, error) {
		return nil, nil
	}
	item := download.Item{Path: filepath.Join(t.TempDir(), "sample.mp3"), Track: netease.Track{Name: "sample", Artists: []netease.Artist{{Name: "artist"}}, Duration: 200000}}
	for _, tc := range []struct {
		ms         int64
		sure, want bool
	}{{205000, true, true}, {205001, true, false}, {200000, false, false}} {
		findSong = func(ctx context.Context, q songmatch.Query) (songmatch.Match, error) {
			tr := item.Track
			tr.ID = 12
			tr.Duration = tc.ms
			m := songmatch.Match{Track: &tr, Confidence: songmatch.Unsure}
			if tc.sure {
				m.Confidence = songmatch.Sure
			}
			return m, nil
		}
		got, asked := matchOneLocal(context.Background(), item)
		if !asked || (got != nil) != tc.want {
			t.Errorf("ms %v, sure %v, got %v", tc.ms, tc.sure, got)
		}
	}
}

// Unless customized, the lyric and cover folders shown to the user should take effect immediately.
func TestReviewSwitchDownloadFolder(t *testing.T) {
	a := testDownloadApp(t)
	// Keep the legacy cover-directory cleanup out of the test: the index target is a directory.
	a.dl.index = t.TempDir()
	a.settings.path = filepath.Join(t.TempDir(), "settings.json")
	old, shown := player.LyricsFolder, player.LyricsShown
	oldDir := lyricsFolderNow.Load()
	defer func() { player.LyricsFolder, player.LyricsShown = old, shown; lyricsFolderNow.Store(oldDir) }()
	a.useLyricsFolder()
	a.dl.artDir = a.coverFolder()
	a.libraryArt()
	dir := filepath.Join(t.TempDir(), "new")
	a.setDownloadFolder(dir)
	if a.downloadFolder() != dir {
		t.Fatal("download folder change failed")
	}
	if player.LyricsFolder() != a.lyricsFolder() {
		t.Error("player still uses previous default lyrics folder")
	}
	if a.dl.artDir != a.coverFolder() || a.libraryArt() != a.coverFolder() {
		t.Error("cover output still uses previous default folder")
	}
}
