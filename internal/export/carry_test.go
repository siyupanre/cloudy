package export

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A song NetEase gives nothing of, on an export after one that had it,
// keeps what that one said of it, marked so (fork).
func TestBackupKeepsTakenDownSongs(t *testing.T) {
	dir := t.TempDir()
	gone := false
	call := func(p string, d map[string]any) (json.RawMessage, error) {
		switch p {
		case "/api/user/playlist":
			return json.RawMessage(`{"code":200,"playlist":[{"id":77,"name":"demo","creator":{"userId":42},"trackCount":2}],"more":false}`), nil
		case "/api/v6/playlist/detail":
			return json.RawMessage(`{"code":200,"playlist":{"id":77,"trackCount":2,"trackIds":[{"id":12},{"id":13}]}}`), nil
		case "/api/v3/song/detail":
			if gone {
				return json.RawMessage(`{"code":200,"songs":[{"id":13,"name":"还在","ar":[{"name":"甲"}],"al":{"id":1,"name":"专辑"},"dt":200000}]}`), nil
			}
			return json.RawMessage(`{"code":200,"songs":[{"id":12,"name":"下架的歌","ar":[{"name":"乙"}],"al":{"id":2,"name":"旧专辑"},"dt":180000},{"id":13,"name":"还在","ar":[{"name":"甲"}],"al":{"id":1,"name":"专辑"},"dt":200000}]}`), nil
		}
		return fake(0)(p, d)
	}
	opt := Options{Call: call, Refused: func(error) bool { return true }}
	if _, err := Run(context.Background(), Playlists, dir, opt); err != nil {
		t.Fatal(err)
	}
	gone, opt.Refresh = true, true
	out, err := Run(context.Background(), Playlists, dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(out, "所有歌曲.csv"))
	if !strings.Contains(string(b), "下架的歌") || !strings.Contains(string(b), "沿用上次导出的资料") {
		t.Errorf("the song taken down lost what was known of it:\n%s", b)
	}
	j, _ := os.ReadFile(filepath.Join(out, "歌单备份.json"))
	if !strings.Contains(string(j), "下架的歌") || !strings.Contains(string(j), "资料来源") {
		t.Errorf("the backup lost it:\n%s", j)
	}
}
