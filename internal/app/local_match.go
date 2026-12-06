package app

import (
	"os"
	"strings"
	"time"
	"unicode"

	"netease-music-mygo/internal/netease"
)

// localIndex is what the player looks a NetEase song up in, to play it from
// a file the listener has rather than from the network (#84): the local
// music folders' files that say which NetEase song they are, by its ID, and
// every file of theirs that does not, by its title and first artist. By
// name, a song NetEase won't play is always found (fork: a VIP song kept
// from a month with VIP, converted from NCM, carries no ID); one it would
// play only with PreferLocal. The downloads' own are a.dl.files.
type localIndex struct {
	ids    map[int64]string
	byName map[string][]localCandidate
	prefer bool // PreferLocal: by name for every song
}

// localCandidate is a file a song might be, and how long it plays.
type localCandidate struct {
	path     string
	duration int64 // milliseconds
}

// localMatchSlack is how far apart a file and a song may run and still be
// taken for one another: a live take or a remix of the same name runs
// longer or shorter than that.
const localMatchSlack = 2000

// noteLocalFiles builds the index again, after the library, the downloads
// or the setting changed. On the main thread; the player reads it on its
// own.
func (a *app) noteLocalFiles() {
	idx := &localIndex{ids: map[int64]string{}, byName: map[string][]localCandidate{}, prefer: a.settings.PreferLocal}
	for _, it := range a.lib.items {
		if id := it.Track.ID; id > 0 && idx.ids[id] == "" {
			idx.ids[id] = it.Path
		}
	}
	add := func(tr netease.Track, path string) {
		if tr.ID > 0 || path == "" {
			return // a NetEase song's file is found by its ID
		}
		artist := ""
		if len(tr.Artists) > 0 {
			artist = tr.Artists[0].Name
		}
		seen := map[string]bool{}
		for _, name := range localArtistNames(artist) {
			if key := localNameKey(tr.Name, name); key != "" && !seen[key] {
				seen[key] = true
				idx.byName[key] = append(idx.byName[key], localCandidate{path, tr.Duration})
			}
		}
	}
	for _, it := range a.lib.items {
		add(it.Track, it.Path)
	}
	for _, it := range a.dl.items {
		add(it.Track, it.Path)
	}
	a.localFiles.Store(idx)
}

// localFileFor is the file the song t plays from, or "" for the network: a
// download of it, a file of the local music folders that says it is the
// song, or one by its title and first artist and as long, for a song
// NetEase won't play, or any with PreferLocal. It is safe on any goroutine.
func (a *app) localFileFor(t netease.Track) string {
	if path := a.downloadedFile(t.ID); path != "" {
		return path
	}
	idx, _ := a.localFiles.Load().(*localIndex)
	if idx == nil {
		return ""
	}
	if path := idx.ids[t.ID]; path != "" {
		return path
	}
	if idx.byName == nil || t.Duration <= 0 || !idx.prefer && t.Playable() {
		return ""
	}
	for _, c := range idx.byName[localMatchKey(t)] {
		if c.duration > 0 && max(c.duration-t.Duration, t.Duration-c.duration) <= localMatchSlack {
			return c.path
		}
	}
	return ""
}

// playableHere reports whether tr plays here: NetEase lets the listener
// play it, or they have its file (localFileFor). A song NetEase keeps from
// them that they kept from a month with VIP is neither grey nor skipped.
func (a *app) playableHere(tr *netease.Track) bool {
	if tr.Playable() {
		return true
	}
	return tr.ID > 0 && tr.ProgramID == 0 && a.localFileFor(*tr) != ""
}

// localMatchKey is a song's title and first artist, as a file's tags and
// NetEase may each write them: in any case, full-width or not, spaced
// anyhow. "" without either.
func localMatchKey(t netease.Track) string {
	artist := ""
	if len(t.Artists) > 0 {
		artist = t.Artists[0].Name
	}
	return localNameKey(t.Name, artist)
}

// localNameKey is localMatchKey of a title and an artist.
func localNameKey(title, artist string) string {
	title, artist = localFold(title), localFold(artist)
	if title == "" || artist == "" || artist == localFold("未知歌手") {
		return ""
	}
	return title + "\x00" + artist
}

// localArtistNames are the names a file's artist tag may give its first
// artist as: the tag as written, and, several joined in it ("A/B", "A、B",
// "A; B", as NetEase's own downloads and converters write them), each of
// them. NetEase's first artist is then found among them: read as one name,
// "MARUMOCHI from HoneyWorks/ハコニワリリィ" was no artist NetEase knows,
// and no song of two artists was found by name.
func localArtistNames(tag string) []string {
	names := []string{tag}
	parts := strings.FieldsFunc(tag, func(r rune) bool { return strings.ContainsRune("/／、;；,，&＆", r) })
	if len(parts) > 1 {
		for _, p := range parts {
			if p = strings.TrimSpace(p); p != "" {
				names = append(names, p)
			}
		}
	}
	return names
}

// localFold folds a name for matching.
func localFold(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '　':
			continue
		case r >= '！' && r <= '～':
			r -= 0xfee0 // full-width to half
		case unicode.IsSpace(r):
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// scanDownloadsSoon reads the download folder a while after the window
// opens, for the songs the listener put there since: they play from their
// files at once, the Downloads page not opened first (#84). Only a folder
// there already: none is made for it.
func (a *app) scanDownloadsSoon() {
	time.AfterFunc(6*time.Second, func() {
		a.post(func() {
			if a.dl.loaded {
				return
			}
			if info, err := os.Stat(a.downloadFolder()); err == nil && info.IsDir() {
				a.loadDownloads(true)
			}
		})
	})
}
