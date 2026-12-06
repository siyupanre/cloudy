package netease

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
)

// MatchLocal asks NetEase which song a file is, as its client's 匹配音乐
// does (/api/search/match/new): from the file's title, album and artist
// tags, its length in seconds and its MD5. nil, nil is no song found. What
// it gives is NetEase's guess: whoever asked checks it against the file.
func MatchLocal(ctx context.Context, title, album, artist string, seconds float64, md5 string) (*Track, error) {
	songs, err := json.Marshal([]map[string]any{{
		"title": title, "album": album, "artist": artist,
		"duration": seconds, "persistId": md5,
	}})
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	if err := eapiPostContext(ctx, "/api/search/match/new", map[string]any{"songs": string(songs)}, &raw); err != nil {
		return nil, err
	}
	var st apiError
	if json.Unmarshal(raw, &st) == nil && st.Code != 0 && st.Code != 200 {
		return nil, &RefusedError{Op: "match", Code: st.Code, Msg: st.Message}
	}
	return matchedSong(raw), nil
}

// matchedSong is the first song of a reply's "songs", wherever they are
// (result.songs, data.songs, ...), its fields in either of NetEase's
// spellings (ar or artists, al or album, dt or duration): the reply has no
// documentation to go by.
func matchedSong(raw []byte) *Track {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return nil
	}
	song := findSongs(v, 0)
	if song == nil {
		return nil
	}
	t := &Track{ID: jsonInt(song["id"]), Name: jsonStr(song["name"])}
	if t.ID <= 0 {
		return nil
	}
	artists, _ := song["ar"].([]any)
	if artists == nil {
		artists, _ = song["artists"].([]any)
	}
	for _, a := range artists {
		if m, ok := a.(map[string]any); ok {
			t.Artists = append(t.Artists, Artist{ID: jsonInt(m["id"]), Name: jsonStr(m["name"])})
		}
	}
	album, _ := song["al"].(map[string]any)
	if album == nil {
		album, _ = song["album"].(map[string]any)
	}
	if album != nil {
		t.Album.ID, t.Album.Name = jsonInt(album["id"]), jsonStr(album["name"])
	}
	t.Duration = jsonInt(song["dt"])
	if t.Duration == 0 {
		t.Duration = jsonInt(song["duration"])
	}
	return t
}

func findSongs(v any, depth int) map[string]any {
	if depth > 6 {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		if list, ok := x["songs"].([]any); ok {
			for _, s := range list {
				if m, ok := s.(map[string]any); ok && jsonInt(m["id"]) > 0 {
					return m
				}
			}
		}
		for _, k := range []string{"result", "data"} {
			if m := findSongs(x[k], depth+1); m != nil {
				return m
			}
		}
	case []any:
		for _, e := range x {
			if m := findSongs(e, depth+1); m != nil {
				return m
			}
		}
	}
	return nil
}

func jsonInt(v any) int64 {
	switch x := v.(type) {
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return n
		}
		f, _ := x.Float64()
		return int64(f)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}

func jsonStr(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}
