package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/songmatch"
	"netease-music-mygo/internal/unlock"
)

// NetEase saying matching asks too often is waited for, the file asked
// again; still saying so past the last wait, the run is to stop, nothing
// learnt of the file, for the next run to go on with it.
func TestMatchWaitsWhenTooOften(t *testing.T) {
	oldM, oldF, oldB, oldP := matchLocal, findSong, matchBackoff, searchPace
	defer func() { matchLocal, findSong, matchBackoff, searchPace = oldM, oldF, oldB, oldP }()
	matchLocal = func(context.Context, string, string, string, float64, string) (*netease.Track, error) {
		return nil, nil
	}
	matchBackoff, searchPace = []time.Duration{time.Millisecond, time.Millisecond}, 0
	it := download.Item{Path: filepath.Join(t.TempDir(), "x.mp3"), Track: netease.Track{Name: "歌", Artists: []netease.Artist{{Name: "人"}}, Duration: 200000}}
	refusals, calls := 0, 0
	findSong = func(context.Context, songmatch.Query) (songmatch.Match, error) {
		calls++
		if calls <= refusals {
			return songmatch.Match{}, &netease.RefusedError{Op: "/api/cloudsearch/pc", Code: 405, Msg: "操作频繁，请稍候再试"}
		}
		tr := netease.Track{ID: 9, Name: "歌", Artists: []netease.Artist{{Name: "人"}}, Duration: 200000}
		return songmatch.Match{Track: &tr, Confidence: songmatch.Sure}, nil
	}
	waits := 0
	refusals = 2
	song, asked, held := matchPaced(context.Background(), it, func(time.Duration) { waits++ })
	if held || !asked || song == nil || song.ID != 9 || waits != 2 {
		t.Errorf("refused twice, then found: %v %v %v, %d waits", song, asked, held, waits)
	}
	calls, refusals, waits = 0, 100, 0
	song, asked, held = matchPaced(context.Background(), it, func(time.Duration) { waits++ })
	if !held || asked || song != nil {
		t.Errorf("refused throughout: %v %v %v", song, asked, held)
	}
	// Each reading of its name was searched once a try: the first, and
	// one again after each wait, and no more.
	if calls != 1+len(matchBackoff) {
		t.Errorf("%d searches, refused throughout", calls)
	}
}

// What a refresh of the overseas unlock ended with is said each its own
// way, and only what may pass is tried again.
func TestUnlockFailuresInWords(t *testing.T) {
	for _, tc := range []struct {
		err    error
		words  string
		passes bool
	}{
		{errors.Join(unlock.ErrPageSlow, context.DeadlineExceeded), "没加载完", true},
		{errors.Join(unlock.ErrPageFailed, context.DeadlineExceeded), "没有回应", true},
		{errors.Join(unlock.ErrPageFailed, errors.New("net::ERR_NAME_NOT_RESOLVED")), "ERR_NAME_NOT_RESOLVED", true},
		{errors.Join(unlock.ErrSiteDown, errors.New("HTTP 503")), "HTTP 503", true},
		{unlock.ErrBrowserGone, "中途关闭", true},
		{unlock.ErrBrowserStart, "启动失败", true},
		{unlock.ErrUnverified, "没能确认", false},
		{unlock.ErrSignedOut, "重新登录", false},
		{unlock.ErrWrongAccount, "不是当前账号", false},
	} {
		if got := unlockFailure(tc.err); !strings.Contains(got, tc.words) {
			t.Errorf("%v: %q, want %q in it", tc.err, got, tc.words)
		}
		if unlockPasses(tc.err) != tc.passes {
			t.Errorf("%v: passes %v", tc.err, !tc.passes)
		}
	}
}

// A refresh that worked counts for its account alone; one that failed
// leaves what worked before as it was.
func TestUnlockLastIsTheAccounts(t *testing.T) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.settings.path = filepath.Join(t.TempDir(), "settings.json")
	a.profile = &netease.Profile{UserID: 1}
	a.settings.UnlockLast, a.settings.UnlockAccount = time.Now().Unix(), 1
	if !a.unlockedLately() {
		t.Error("the account's own refresh")
	}
	a.profile = &netease.Profile{UserID: 2}
	if a.unlockedLately() {
		t.Error("another account's refresh counted")
	}
}

// Moving a folder of lyrics where one of the same name is, other, keeps
// both; the same goes, once.
func TestMoveFolderKeepsOthers(t *testing.T) {
	root := t.TempDir()
	old, dir := filepath.Join(root, "old"), filepath.Join(root, "new")
	os.MkdirAll(old, 0o755)
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(old, "a.lrc"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.lrc"), []byte("theirs"), 0o644)
	os.WriteFile(filepath.Join(old, "b.lrc"), []byte("same"), 0o644)
	os.WriteFile(filepath.Join(dir, "b.lrc"), []byte("same"), 0o644)
	moveFolderInto(old, dir)
	if b, _ := os.ReadFile(filepath.Join(dir, "a (旧).lrc")); string(b) != "mine" {
		t.Errorf("the other kept: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.lrc")); string(b) != "theirs" {
		t.Errorf("the one there: %q", b)
	}
	if _, err := os.Stat(filepath.Join(dir, "b (旧).lrc")); err == nil {
		t.Error("the same kept twice")
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the old folder is still there")
	}
}
