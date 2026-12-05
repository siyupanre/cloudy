package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type refusal struct{}

func (refusal) Error() string { return "refused" }

// fake is NetEase for the tests: 130 playlists, three of them the
// listener's, one of 450 songs; songs whose ID ends in 7 taken down; three
// pages of comments.
func fake(delay time.Duration) Caller {
	return func(path string, d map[string]any) (json.RawMessage, error) {
		time.Sleep(delay)
		var v any
		switch path {
		case "/api/nuser/account/get":
			v = map[string]any{"code": 200, "profile": map[string]any{"nickname": "测试用户", "userId": 42}}
		case "/api/user/playlist":
			off, lim := d["offset"].(int), d["limit"].(int)
			var list []any
			for i := off; i < off+lim && i < 130; i++ {
				name := fmt.Sprintf("歌单%d", i)
				if i == 0 {
					name = "=我喜欢的音乐"
				}
				uid, n := 7, 5
				if i < 3 {
					uid = 42
				}
				if i == 0 {
					n = 450
				}
				list = append(list, map[string]any{"id": 1000 + i, "name": name, "creator": map[string]any{"userId": uid}, "trackCount": n})
			}
			v = map[string]any{"code": 200, "playlist": list, "more": off+lim < 130}
		case "/api/v6/playlist/detail":
			id := d["id"].(string)
			n := 5
			if id == "1000" {
				n = 450
			}
			var ids []any
			var pid int
			fmt.Sscan(id, &pid)
			for i := 0; i < n; i++ {
				ids = append(ids, map[string]any{"id": pid*1000 + i})
			}
			v = map[string]any{"code": 200, "playlist": map[string]any{"id": id, "name": "x", "trackCount": n, "trackIds": ids, "createTime": 1700000000000, "updateTime": 1710000000000}}
		case "/api/v3/song/detail":
			var c []struct {
				ID json.Number `json:"id"`
			}
			json.Unmarshal([]byte(d["c"].(string)), &c)
			var songs []any
			for _, x := range c {
				s := x.ID.String()
				if strings.HasSuffix(s, "7") {
					continue
				}
				id, _ := x.ID.Int64()
				songs = append(songs, map[string]any{"id": id, "name": `歌,"` + s + `"`, "ar": []any{map[string]any{"name": "甲"}, map[string]any{"name": "乙"}}, "al": map[string]any{"id": 9, "name": "专辑"}, "dt": 215000})
			}
			v = map[string]any{"code": 200, "songs": songs}
		case "/api/v1/play/record":
			if d["type"] == 1 {
				v = map[string]any{"code": 200, "weekData": []any{map[string]any{"playCount": 3, "score": 100, "song": map[string]any{"id": 1, "name": "-开头", "ar": []any{map[string]any{"name": "A"}}, "al": map[string]any{"name": "B"}, "dt": 200123}}}}
			} else {
				v = map[string]any{"code": 200, "allData": []any{map[string]any{"playCount": 30, "score": 100, "song": map[string]any{"id": 2, "name": "歌2", "ar": []any{map[string]any{"name": "A"}}, "al": map[string]any{"name": "B"}, "dt": 1000}}}}
			}
		case "/api/comment/user/comment/history":
			t := float64(d["time"].(int64))
			if t == 0 {
				t = 1e13
			}
			page, base := 2, 7e12
			if t > 9e12 {
				page, base = 0, 9e12
			} else if t > 8e12 {
				page, base = 1, 8e12
			}
			n := 20
			if page == 2 {
				n = 3
			}
			var cs []any
			for i := 0; i < n; i++ {
				info, _ := json.Marshal(map[string]any{"id": 555, "name": "某歌", "artists": []any{map[string]any{"name": "某人"}}, "album": map[string]any{"name": "某专辑"}})
				cs = append(cs, map[string]any{"commentId": page*100 + i, "time": int64(base) - int64(i), "content": fmt.Sprintf("评论%d-%d", page, i), "likedCount": i, "resourceInfo": string(info)})
			}
			v = map[string]any{"code": 200, "data": map[string]any{"comments": cs, "hasMore": page < 2, "commentCount": 43}}
		default:
			return nil, refusal{}
		}
		return json.Marshal(v)
	}
}

func run(t *testing.T, ctx context.Context, kind Kind, dir string, delay time.Duration) (string, error) {
	return Run(ctx, kind, dir, Options{Call: fake(delay), Refused: func(err error) bool { return errors.As(err, &refusal{}) }, Log: func(s string) { t.Log(s) }})
}

// Stopping keeps what was fetched; the next export goes on and fetches no
// chunk twice.
func TestStopResume(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	_, err := run(t, ctx, Playlists, dir, 0)
	if !errors.Is(err, ErrStopped) {
		t.Fatalf("err = %v", err)
	}
	caches, _ := filepath.Glob(filepath.Join(dir, "歌单导出/_断点续传/*.json"))
	if len(caches) == 0 {
		t.Fatal("nothing cached")
	}
	calls := 0
	o := Options{Call: func(p string, d map[string]any) (json.RawMessage, error) {
		if p == "/api/v3/song/detail" {
			calls++
		}
		return fake(0)(p, d)
	}}
	if _, err := Run(context.Background(), Playlists, dir, o); err != nil {
		t.Fatal(err)
	}
	t.Logf("cached %d playlists before stopping; fetched %d chunks after", len(caches), calls)
	if calls >= 5 { // 450 songs = 3 chunks, two more of 5 = 5 in all
		t.Fatalf("fetched %d chunks again", calls)
	}
}

// A refusal is told at once, not tried three times.
func TestRefusalNotRetried(t *testing.T) {
	n := 0
	o := Options{
		Call:    func(string, map[string]any) (json.RawMessage, error) { n++; return nil, refusal{} },
		Refused: func(err error) bool { return errors.As(err, &refusal{}) },
	}
	_, err := Run(context.Background(), Rank, t.TempDir(), o)
	var f *Failure
	if !errors.As(err, &f) || n != 1 {
		t.Fatalf("err = %v after %d calls", err, n)
	}
}

// The CSVs open in Excel as they did from the Python tools: its mark,
// CRLF, quotes where needed, and no formula from a song's name.
func TestCSVForExcel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.csv")
	if err := writeCSV(path, []string{"名", "x"}, []map[string]string{{"名": `歌,"1"`, "x": "-开头"}}, true); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := "\uFEFF名,x\r\n\"歌,\"\"1\"\"\",'-开头\r\n"
	if string(b) != want {
		t.Fatalf("got %q, want %q", b, want)
	}
}

// Everything the exports wrote goes into each kind's own folder, and the
// playlists keep a taken-down song in its place.
func TestFilesAndTakenDown(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []Kind{Rank, Subscribed, Comments, Playlists} {
		if _, err := run(t, context.Background(), k, dir, 0); err != nil {
			t.Fatal(k, err)
		}
	}
	for _, f := range []string{
		"听歌排行导出/听歌排行汇总.csv", "收藏歌单名称导出/收藏的歌单名称.txt",
		"历史评论/comments_with_songs.csv", "歌单导出/所有歌曲.csv", "歌单导出/每个歌单单独CSV",
	} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "歌单导出/所有歌曲.csv"))
	if !strings.Contains(string(b), "1000007,https://music.163.com/#/song?id=1000007") || !strings.Contains(string(b), "否（可能下架/隐藏）") {
		t.Error("a taken-down song lost its place")
	}
	if n := strings.Count(string(b), "\r\n"); n != 1+450+5+5 {
		t.Errorf("%d lines, want a header and 460 songs", n)
	}
}
