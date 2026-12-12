package export

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// After a successful export, a detail failure or cancellation must preserve the last full backup.
func TestReviewBackupFailure(t *testing.T) {
	for _, mode := range []string{"all_details_failed", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fail := false
			opt := Options{Refused: func(error) bool { return true }, Call: func(p string, d map[string]any) (json.RawMessage, error) {
				switch p {
				case "/api/user/playlist":
					return json.RawMessage(`{"code":200,"playlist":[{"id":77,"name":"demo","creator":{"userId":42},"trackCount":1}],"more":false}`), nil
				case "/api/v6/playlist/detail":
					if fail {
						if mode == "cancel" {
							cancel()
						}
						return nil, refusal{}
					}
					return json.RawMessage(`{"code":200,"playlist":{"id":77,"trackCount":1,"trackIds":[{"id":12}]}}`), nil
				default:
					return fake(0)(p, d)
				}
			}}
			out, err := Run(ctx, Playlists, dir, opt)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(out, "歌单备份.json")
			old, err := os.ReadFile(path)
			if err != nil || !bytes.Contains(old, []byte(`"歌单数": 1`)) {
				t.Fatalf("bad control %v %s", err, old)
			}
			fail = true
			_, err = Run(ctx, Playlists, dir, opt)
			if err == nil {
				t.Error("reported success after all detail requests failed")
			}
			now, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(old, now) {
				t.Errorf("previous backup changed, now zero playlists = %v", bytes.Contains(now, []byte(`"歌单数": 0`)))
			}
		})
	}
}
