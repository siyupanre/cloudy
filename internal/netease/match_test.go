package netease

import "testing"

// The matched song is read wherever the reply puts it, in either spelling
// of its fields; a reply without one is no song.
func TestMatchedSong(t *testing.T) {
	for _, raw := range []string{
		`{"code":200,"result":{"songs":[{"id":123,"name":"歌","ar":[{"id":5,"name":"人"}],"al":{"id":9,"name":"盤"},"dt":256000}]}}`,
		`{"code":200,"data":{"songs":[{"id":"123","name":"歌","artists":[{"id":5,"name":"人"}],"album":{"id":9,"name":"盤"},"duration":256000}]}}`,
		`{"code":200,"result":[{"songs":[{"id":0},{"id":123,"name":"歌","ar":[{"name":"人"}],"dt":256000}]}]}`,
	} {
		s := matchedSong([]byte(raw))
		if s == nil || s.ID != 123 || s.Name != "歌" || len(s.Artists) != 1 || s.Artists[0].Name != "人" || s.Duration != 256000 {
			t.Errorf("%s: got %+v", raw, s)
		}
	}
	for _, raw := range []string{`{"code":200,"result":{}}`, `{"code":200,"result":{"songs":[]}}`, `not json`} {
		if s := matchedSong([]byte(raw)); s != nil {
			t.Errorf("%s: got %+v", raw, s)
		}
	}
}
