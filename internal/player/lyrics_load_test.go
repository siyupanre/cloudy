package player

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"netease-music-mygo/internal/lyrics"
	"netease-music-mygo/internal/netease"
)

// lyricsFixture is a player of a song whose posts the test runs, its lyrics
// timed by line on NetEase.
func lyricsFixture(t *testing.T) (*Player, func()) {
	t.Helper()
	own, more, of := OwnLyrics, MoreWords, lyricsOf
	t.Cleanup(func() { OwnLyrics, MoreWords, lyricsOf = own, more, of })
	OwnLyrics, MoreWords = nil, nil
	lyricsOf = func(int64) (netease.LyricTexts, error) {
		return netease.LyricTexts{LRC: "[00:01]line one\n[00:05]line two"}, nil
	}
	posts := make(chan func(), 8)
	p := &Player{track: &netease.Track{ID: 7}, post: func(f func()) { posts <- f }}
	return p, func() {
		t.Helper()
		select {
		case f := <-posts:
			f()
		case <-time.After(3 * time.Second):
			t.Fatal("nothing was posted")
		}
	}
}

func every(netease.Track) bool { return true }

// later holds back what fetch gives until the returned function is called:
// lyrics that are there as they are asked for show at once, with no post.
func later[A, B any](fetch func(A) B) (held func(A) B, let func()) {
	gate := make(chan struct{})
	return func(a A) B {
		<-gate
		return fetch(a)
	}, func() { close(gate) }
}

func words(text string) []lyrics.Line { return []lyrics.Line{{Text: text}} }

// Going back to a song's own lyrics looks for words elsewhere again (#139).
func TestReloadedLyricsLookForWords(t *testing.T) {
	p, run := lyricsFixture(t)
	MoreWords = func(netease.Track) []lyrics.Line { return words("word by word") }
	var let func()
	OwnLyrics, let = later(func(netease.Track) []lyrics.Line { return nil })
	p.ReloadLyrics(every)
	let()
	run()
	if len(p.lyrics) != 2 {
		t.Fatalf("lines %+v", p.lyrics)
	}
	run()
	if p.lyrics[0].Text != "word by word" {
		t.Fatalf("lines %+v", p.lyrics)
	}
}

// The lyrics of a song asked for twice are the later ones, whichever come
// last (#142).
func TestLateLyricsKeepNewer(t *testing.T) {
	p, run := lyricsFixture(t)
	old, newer := &lyricsLoad{done: make(chan struct{})}, &lyricsLoad{done: make(chan struct{})}
	p.showLyrics(*p.track, old)
	p.showLyrics(*p.track, newer)
	newer.lines = words("newer")
	close(newer.done)
	run()
	old.lines = words("older")
	close(old.done)
	run()
	if p.lyrics[0].Text != "newer" {
		t.Fatalf("older lyrics replaced the newer: %+v", p.lyrics)
	}
}

// Words found after the listener chose lyrics of their own do not replace
// them (#142).
func TestLateWordsKeepOwnLyrics(t *testing.T) {
	p, run := lyricsFixture(t)
	asked, found := make(chan struct{}), make(chan struct{})
	MoreWords = func(netease.Track) []lyrics.Line {
		close(asked)
		<-found
		return words("found late")
	}
	var let func()
	OwnLyrics, let = later(func(netease.Track) []lyrics.Line { return nil })
	p.showLyrics(*p.track, startLyrics(*p.track))
	let()
	run()
	<-asked
	OwnLyrics, let = later(func(netease.Track) []lyrics.Line { return words("own") })
	p.ReloadLyrics(every)
	let()
	run()
	close(found)
	run()
	if p.lyrics[0].Text != "own" {
		t.Fatalf("the listener's own lyrics were replaced: %+v", p.lyrics)
	}
}

// Lyrics chosen for the song loaded to play next are what it plays with
// (#141).
func TestPreloadTakesOwnLyrics(t *testing.T) {
	p, _ := lyricsFixture(t)
	next := netease.Track{ID: 8}
	p.pre = &preload{id: 8, track: next, words: startLyrics(next)}
	<-p.pre.words.done
	OwnLyrics = func(t netease.Track) []lyrics.Line {
		if t.ID == 8 {
			return words("own")
		}
		return nil
	}
	p.ReloadLyrics(func(t netease.Track) bool { return t.ID == 8 })
	<-p.pre.words.done
	if lines := p.pre.words.lines; len(lines) != 1 || lines[0].Text != "own" {
		t.Fatalf("next plays with %+v", lines)
	}
	if p.lyricsGen != 0 {
		t.Fatal("what plays was loaded again too")
	}
}

// A song that comes in preloaded looks for words elsewhere as any other.
func TestPreloadedLyricsLookForWords(t *testing.T) {
	p, run := lyricsFixture(t)
	MoreWords = func(netease.Track) []lyrics.Line { return words("word by word") }
	load := startLyrics(*p.track)
	<-load.done
	p.showLyrics(*p.track, load)
	if !p.lyricsLoaded || len(p.lyrics) != 2 {
		t.Fatal("a preload's lyrics did not show at once")
	}
	run()
	if p.lyrics[0].Text != "word by word" {
		t.Fatalf("lines %+v", p.lyrics)
	}
}

// A lyrics fetch that fails is tried again, and lyrics that come on a later
// try show; one that keeps failing says so, not that the song has none
// (#545).
func TestFailedLyricsRetryThenSayFailed(t *testing.T) {
	p, _ := lyricsFixture(t)
	old := lyricsRetry
	t.Cleanup(func() { lyricsRetry = old })
	lyricsRetry = []time.Duration{time.Millisecond, time.Millisecond}
	tries := 0
	lyricsOf = func(int64) (netease.LyricTexts, error) {
		tries++
		if tries < 3 {
			return netease.LyricTexts{}, unreachable
		}
		return netease.LyricTexts{LRC: "[00:01]back"}, nil
	}
	load := startLyrics(*p.track)
	<-load.done
	if load.failed || len(load.lines) != 1 || tries != 3 {
		t.Fatalf("after %d tries: failed %v, lines %+v", tries, load.failed, load.lines)
	}
	tries = -10
	load = startLyrics(*p.track)
	<-load.done
	if !load.failed || len(load.lines) != 0 || tries != -7 {
		t.Fatalf("after %d tries: failed %v, lines %+v", tries+10, load.failed, load.lines)
	}
	p.showLyrics(*p.track, load)
	if !p.LyricsFailed() {
		t.Fatal("lyrics that could not be fetched show as none")
	}
}

// Lyrics NetEase answered it has none to give of are not asked again, and
// show as none, not as failed; ones no one waits for stop being asked (review).
func TestLyricsRetryOnlyWhatMayCome(t *testing.T) {
	p, _ := lyricsFixture(t)
	old := lyricsRetry
	t.Cleanup(func() { lyricsRetry = old })
	lyricsRetry = []time.Duration{time.Millisecond, time.Millisecond}
	tries := 0
	lyricsOf = func(int64) (netease.LyricTexts, error) {
		tries++
		return netease.LyricTexts{}, errors.New("netease: /api/song/lyric: code 404 not found")
	}
	load := startLyrics(*p.track)
	<-load.done
	if load.failed || tries != 1 {
		t.Fatalf("unsupported: %d tries, failed %v", tries, load.failed)
	}
	lyricsRetry = []time.Duration{time.Hour}
	tries = 0
	lyricsOf = func(int64) (netease.LyricTexts, error) {
		tries++
		return netease.LyricTexts{}, unreachable
	}
	load = startLyrics(*p.track)
	load.abandon()
	select {
	case <-load.done:
	case <-time.After(3 * time.Second):
		t.Fatal("an abandoned load waits out its retry")
	}
	if tries != 1 {
		t.Fatalf("%d tries", tries)
	}
}

// unreachable is NetEase out of reach, as the HTTP client says it.
var unreachable = &url.Error{Op: "Get", URL: "https://music.163.com/api/song/lyric", Err: errors.New("connection reset")}

// A song with lyrics of its own beside it shows them, not 加载失败, while
// NetEase is out of reach: lyrics found anywhere are no failure (fork).
func TestLyricsFromFileAreNoFailureOffline(t *testing.T) {
	lyricsFixture(t)
	old := lyricsRetry
	t.Cleanup(func() { lyricsRetry = old })
	lyricsRetry = []time.Duration{time.Millisecond}
	lyricsOf = func(int64) (netease.LyricTexts, error) { return netease.LyricTexts{}, unreachable }
	dir := t.TempDir()
	song := filepath.Join(dir, "a.mp3")
	os.WriteFile(song, []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.lrc"), []byte("[00:01.00]第一句\n"), 0o644)
	load := startLyrics(netease.Track{ID: 7, LocalPath: song})
	<-load.done
	if load.failed || len(load.lines) != 1 {
		t.Fatalf("failed %v, lines %+v", load.failed, load.lines)
	}
}

// NetEase answering 503, busy, is asked again like one out of reach, and
// says 加载失败 if it stays so; a code that says no is asked once (fork,
// after the review of build-26).
func TestLyricsRetryWhileNetEaseBusy(t *testing.T) {
	lyricsFixture(t)
	old, oldTransport := lyricsRetry, http.DefaultTransport
	t.Cleanup(func() { lyricsRetry, http.DefaultTransport = old, oldTransport })
	lyricsRetry = []time.Duration{time.Millisecond, time.Millisecond}
	lyricsOf = netease.LyricsWithRoman
	for _, c := range []struct {
		name       string
		status     int
		body       string
		tries      int
		wantFailed bool
	}{
		{"busy", 503, `{"code":503,"message":"service unavailable"}`, 3, true},
		{"refused", 200, `{"code":-460,"message":"Cheating"}`, 1, false},
	} {
		tries := 0
		http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/song/lyric" {
				tries++
			}
			return &http.Response{StatusCode: c.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(c.body)), Request: r}, nil
		})
		load := startLyrics(netease.Track{ID: 7})
		<-load.done
		if tries != c.tries || load.failed != c.wantFailed {
			t.Errorf("%s: %d tries, failed %v", c.name, tries, load.failed)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
