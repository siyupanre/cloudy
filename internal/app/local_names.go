package app

import (
	"path/filepath"
	"regexp"
	"strings"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/local"
	"netease-music-mygo/internal/netease"
)

// A file with no tags is named by its file's name (local.infer): "artist -
// title", as Cloudy reads it, though as many are "title - artist", and
// others "artist-title", "001.title-artist", "title artist" (fork). No file
// says which: matching tries each way it may be read, and NetEase's
// answer says which it was.

// nameReading is a way a file may name its song.
type nameReading struct{ title, artist string }

// fileNoise is what apps add to the names of the files they save: [qmms2],
// 【玄音高端无损】, [music.migu.cn].
var fileNoise = regexp.MustCompile(`(?i)\s*[\[【](?:[a-z]{0,2}ms\d*|[^\]】]*(?:无损|高品质|music\.migu\.cn)[^\]】]*)[\]】]\s*`)

// fileNumber is a number before a name, where it sits in a list: "072.",
// "001-", "117 ".
var fileNumber = regexp.MustCompile(`^\d{1,4}\s*[.\-_、]\s*|^\d{1,4}\s+`)

// namedByFile reports whether the file of it is named by its file's name,
// having no tags of its title and artist.
func namedByFile(it download.Item) bool {
	artist, title := local.NameFromFile(it.Path)
	got := it.Track.ArtistNames()
	if got == "未知歌手" {
		got = ""
	}
	return it.Track.Name == title && localFold(got) == localFold(artist)
}

// trackArtist is tr's first artist, "" for none or NetEase's 未知歌手.
func trackArtist(tr netease.Track) string {
	if len(tr.Artists) == 0 || tr.Artists[0].Name == "未知歌手" {
		return ""
	}
	return tr.Artists[0].Name
}

// nameReadings are the ways the file of it may name its song, the likeliest
// first: as its tags, or Cloudy, read it; and, named by its file's name or
// with no artist, its name read each way round.
func nameReadings(it download.Item) []nameReading {
	readings := []nameReading{{it.Track.Name, trackArtist(it.Track)}}
	if !namedByFile(it) && trackArtist(it.Track) != "" {
		return readings
	}
	stem := strings.TrimSuffix(filepath.Base(it.Path), filepath.Ext(it.Path))
	stem = strings.TrimSpace(fileNumber.ReplaceAllString(strings.TrimSpace(fileNoise.ReplaceAllString(stem, " ")), ""))
	seen := map[string]bool{localFold(readings[0].title) + "\x00" + localFold(readings[0].artist): true}
	addReading := func(title, artist string) {
		title, artist = strings.TrimSpace(title), strings.TrimSpace(artist)
		key := localFold(title) + "\x00" + localFold(artist)
		if localFold(title) != "" && !seen[key] {
			seen[key] = true
			readings = append(readings, nameReading{title, artist})
		}
	}
	split := false
	for _, sep := range []string{" - ", " – ", "--", "-", "_"} {
		if strings.Count(stem, sep) == 1 {
			x, y, _ := strings.Cut(stem, sep)
			addReading(y, x) // artist - title
			addReading(x, y) // title - artist
			split = true
			break
		}
	}
	if !split && strings.Count(stem, " ") == 1 && !strings.ContainsFunc(stem, func(r rune) bool { return r < 0x80 && r != ' ' && (r < '0' || r > '9') }) {
		// "老男孩 筷子兄弟": a space between, in a name of no Latin letters.
		x, y, _ := strings.Cut(stem, " ")
		addReading(x, y)
		addReading(y, x)
	}
	addReading(stem, "")
	return readings
}
