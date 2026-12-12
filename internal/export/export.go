// Package export saves the listener's own data from NetEase Cloud Music to
// files they can keep and open in Excel: their comments, their listening
// ranks, the playlists they made with every song, and the names of the
// playlists they saved. The files are those of the small Python tools the
// listener used before (the same names, columns and encodings), so that
// new exports sit with the old ones.
//
// It only reads. Nothing goes out to NetEase but the requests, and no
// cookie goes into the files.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kind is what an export saves.
type Kind string

const (
	Comments   Kind = "comments"   // 历史评论
	Rank       Kind = "rank"       // 听歌排行
	Playlists  Kind = "playlists"  // 我创建的歌单
	Subscribed Kind = "subscribed" // 收藏的歌单名称
	// The app's own two (local.go): it knows the files.
	LocalSongs    Kind = "local-songs"    // 本地歌曲列表
	PlaylistMatch Kind = "playlist-match" // 歌单匹配情况
)

// Title is what the listener calls it.
func (k Kind) Title() string {
	switch k {
	case Comments:
		return "历史评论"
	case Rank:
		return "听歌排行"
	case Playlists:
		return "我创建的歌单"
	case Subscribed:
		return "收藏的歌单名称"
	case LocalSongs:
		return "本地歌曲列表"
	case PlaylistMatch:
		return "歌单匹配情况"
	}
	return string(k)
}

// Options say how an export goes.
type Options struct {
	Call    Caller
	Refused func(error) bool // a refusal is not tried again
	Log     func(string)     // what it is doing, in words for the listener
	Refresh bool             // playlists: fetch every song again, past the cache
}

// Run saves kind under dir, in a folder of its own, and returns that
// folder. Cancelling ctx stops it: ErrStopped.
func Run(ctx context.Context, kind Kind, dir string, o Options) (string, error) {
	j := &job{ctx: ctx, call: o.Call, refused: o.Refused, log: o.Log, refresh: o.Refresh}
	var out string
	var err error
	switch kind {
	case Comments:
		out, err = j.comments(filepath.Join(dir, "历史评论"))
	case Rank:
		out, err = j.rank(filepath.Join(dir, "听歌排行导出"))
	case Playlists:
		out, err = j.playlists(filepath.Join(dir, "歌单导出"))
	case Subscribed:
		out, err = j.subscribed(filepath.Join(dir, "收藏歌单名称导出"))
	default:
		return "", fmt.Errorf("export: unknown kind %q", kind)
	}
	if err != nil && ctx.Err() != nil {
		return out, ErrStopped
	}
	return out, err
}

// ---- 历史评论 ----

var commentFields = []string{"comment_id", "time", "content", "liked_count", "resource_id", "resource_type", "resource_name", "resource_url"}
var enrichFields = []string{"comment_id", "time", "content", "liked_count", "resource_type", "song_id", "song_name", "artists", "album", "song_url", "resource_name", "thread_id"}

func (j *job) comments(dir string) (string, error) {
	uid, _, err := j.account()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	state := filepath.Join(dir, "comments_pages_"+uid+".jsonl")

	// Pages fetched before: an export that stopped goes on from its last
	// one; one that finished starts again, to take in new comments.
	var pages []map[string]any
	if b, err := os.ReadFile(state); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			v, err := decode([]byte(line))
			if err != nil {
				return "", fail("断点文件 %s 损坏，删掉它再导出一次", filepath.Base(state))
			}
			pages = append(pages, obj(v))
		}
	}
	var cursor any = 0
	if len(pages) > 0 {
		last := obj(pages[len(pages)-1]["data"])
		list, _ := arr(last["comments"])
		if truthy(last["hasMore"]) && len(list) > 0 {
			cursor = obj(list[len(list)-1])["time"]
			j.logf("发现上次没导完的进度（%d 页），从断点继续", len(pages))
		} else {
			j.logf("上次已经完整导出过，这次重新完整导出一遍")
			pages = nil
			os.Remove(state)
		}
	}

	seen := map[string]bool{}
	for cursor != nil {
		key := str(cursor)
		if seen[key] {
			return "", fail("分页游标重复，已停止，避免无限循环")
		}
		seen[key] = true
		t, _ := num(cursor)
		payload, err := j.get("/api/comment/user/comment/history", map[string]any{
			"compose_reminder": "true", "compose_hot_comment": "true",
			"limit": 20, "user_id": uid, "time": int64(t),
		})
		if err != nil {
			return "", err
		}
		data := obj(payload["data"])
		list, ok := arr(data["comments"])
		if !ok {
			return "", fail("接口没有返回预期的评论列表，请检查登录或接口变更")
		}
		if len(list) == 0 && truthy(data["hasMore"]) {
			return "", fail("接口说还有数据，但这一页是空的")
		}
		pages = append(pages, payload)
		line, _ := json.Marshal(payload)
		f, err := os.OpenFile(state, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return "", err
		}
		f.Write(append(line, '\n'))
		f.Close()
		j.logf("第 %d 页：%d 条；官方计数：%s", len(pages), len(list), orWord(str(data["commentCount"]), "未知"))
		cursor = nil
		if truthy(data["hasMore"]) && len(list) > 0 {
			cursor = obj(list[len(list)-1])["time"]
			if cursor == nil {
				return "", fail("缺少下一页的 time 游标")
			}
			if err := j.sleep(1200 * time.Millisecond); err != nil {
				return "", err
			}
		}
	}

	unique := map[string]map[string]any{}
	for _, page := range pages {
		list, _ := arr(obj(page["data"])["comments"])
		for _, v := range list {
			c := obj(v)
			key := str(c["commentId"])
			if key == "" || key == "0" {
				b, _ := json.Marshal([]any{c["time"], c["content"]})
				key = string(b)
			}
			unique[key] = c
		}
	}
	raw := make([]map[string]any, 0, len(unique))
	for _, c := range unique {
		raw = append(raw, c)
	}
	sort.SliceStable(raw, func(a, b int) bool {
		x, _ := num(raw[a]["time"])
		y, _ := num(raw[b]["time"])
		return x < y
	})
	if err := writeJSON(filepath.Join(dir, "comments.json"), raw); err != nil {
		return "", err
	}
	rows := make([]map[string]string, 0, len(raw))
	for _, c := range raw {
		res := obj(c["resource"])
		rid := orWord(str(c["resourceId"]), str(res["id"]))
		rtype := orWord(str(c["resourceType"]), str(res["type"]))
		url := ""
		if rid != "" && (strings.EqualFold(rtype, "song") || rtype == "0" || rtype == "1") {
			url = "https://music.163.com/#/song?id=" + rid
		}
		rows = append(rows, map[string]string{
			"comment_id": str(c["commentId"]), "time": isoLocal(c["time"]), "content": str(c["content"]),
			"liked_count": str(c["likedCount"]), "resource_id": rid, "resource_type": rtype,
			"resource_name": str(res["name"]), "resource_url": url,
		})
	}
	if err := writeCSV(filepath.Join(dir, "comments.csv"), commentFields, rows, false); err != nil {
		return "", err
	}
	j.logf("完成：%d 条去重评论 → comments.json、comments.csv", len(raw))
	return dir, j.enrich(dir, raw)
}

// enrich adds each comment's song, read from its resourceInfo, as
// enrich_netease_comments.py did.
func (j *job) enrich(dir string, raw []map[string]any) error {
	enriched := make([]map[string]any, 0, len(raw))
	rows := make([]map[string]string, 0, len(raw))
	found := 0
	for _, c := range raw {
		info := map[string]any{}
		switch x := c["resourceInfo"].(type) {
		case map[string]any:
			info = x
		case string:
			if v, err := decode([]byte(x)); err == nil {
				info = obj(v)
			}
		}
		id := str(info["id"])
		name := str(info["name"])
		albumV, albumIsObj := info["album"].(map[string]any)
		if !albumIsObj {
			albumV, albumIsObj = info["al"].(map[string]any)
		}
		_, hasArtists := arr(info["artists"])
		_, hasAr := arr(info["ar"])
		isSong := id != "" && id != "0" && (hasArtists || hasAr || albumIsObj)
		url, sid, sname, sart, salb := "", "", "", "", ""
		if isSong {
			found++
			url = "https://music.163.com/#/song?id=" + id
			sid, sname, sart = id, name, artists(info)
			if albumIsObj {
				salb = str(albumV["name"])
			}
		}
		e := map[string]any{}
		for k, v := range c {
			e[k] = v
		}
		e["song_id"], e["song_name"], e["artists"], e["album"] = sid, sname, sart, salb
		e["song_url"], e["resource_name"], e["resource_info_parsed"] = url, name, info
		enriched = append(enriched, e)
		rows = append(rows, map[string]string{
			"comment_id": str(c["commentId"]), "time": isoLocal(c["time"]), "content": str(c["content"]),
			"liked_count": str(c["likedCount"]), "resource_type": str(c["resourceType"]),
			"song_id": sid, "song_name": sname, "artists": sart, "album": salb, "song_url": url,
			"resource_name": name, "thread_id": str(c["threadId"]),
		})
	}
	if err := writeJSON(filepath.Join(dir, "comments_with_songs.json"), enriched); err != nil {
		return err
	}
	if err := writeCSV(filepath.Join(dir, "comments_with_songs.csv"), enrichFields, rows, false); err != nil {
		return err
	}
	j.logf("补全歌曲信息：识别出歌曲 %d 条，未识别 %d 条", found, len(rows)-found)
	return nil
}

func orWord(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// ---- 听歌排行 ----

var rankFields = []string{"榜单", "排名", "歌曲名称", "歌手", "专辑", "播放次数", "个人热度分", "歌曲ID", "歌曲链接", "时长(秒)"}

func board(data map[string]any, key string) ([]any, error) {
	v, ok := data[key]
	if !ok {
		v, ok = obj(data["data"])[key]
	}
	list, isList := arr(v)
	if !ok || !isList {
		return nil, fail("没有找到预期的 %s 列表。可能是接口变了、听歌排行设为隐藏或没有权限；之前的导出没有被覆盖", key)
	}
	return list, nil
}

func rankRows(list []any, name string) ([]map[string]string, error) {
	rows := make([]map[string]string, 0, len(list))
	for i, v := range list {
		rec, ok := v.(map[string]any)
		if !ok {
			return nil, fail("%s 第 %d 条记录格式不对，停止导出", name, i+1)
		}
		song := obj(rec["song"])
		album := obj(song["al"])
		if len(album) == 0 {
			album = obj(song["album"])
		}
		id := str(song["id"])
		dur := ""
		d, ok := num(song["dt"])
		if !ok {
			d, ok = num(song["duration"])
		}
		if ok {
			dur = strconv.FormatFloat(float64(int64(d/10+0.5))/100, 'f', -1, 64)
		}
		link := ""
		if id != "" {
			link = "https://music.163.com/#/song?id=" + id
		}
		rows = append(rows, map[string]string{
			"榜单": name, "排名": strconv.Itoa(i + 1), "歌曲名称": str(song["name"]), "歌手": artists(song),
			"专辑": str(album["name"]), "播放次数": str(rec["playCount"]), "个人热度分": str(rec["score"]),
			"歌曲ID": id, "歌曲链接": link, "时长(秒)": dur,
		})
	}
	return rows, nil
}

func (j *job) rank(dir string) (string, error) {
	uid, nickname, err := j.account()
	if err != nil {
		return "", err
	}
	j.logf("正在获取【所有时间】排行……")
	allRes, err := j.get("/api/v1/play/record", map[string]any{"uid": uid, "type": 0})
	if err != nil {
		return "", err
	}
	allRaw, err := board(allRes, "allData")
	if err != nil {
		return "", err
	}
	j.logf("  读取 %d 首", len(allRaw))
	j.logf("正在获取【最近一周】排行……")
	weekRes, err := j.get("/api/v1/play/record", map[string]any{"uid": uid, "type": 1})
	if err != nil {
		return "", err
	}
	weekRaw, err := board(weekRes, "weekData")
	if err != nil {
		return "", err
	}
	j.logf("  读取 %d 首", len(weekRaw))
	if len(allRaw) == 0 && len(weekRaw) == 0 {
		return "", fail("两个榜单都是 0 条：可能还没有播放记录，或排行不可见。为免覆盖旧的导出，已停止")
	}
	all, err := rankRows(allRaw, "所有时间")
	if err != nil {
		return "", err
	}
	week, err := rankRows(weekRaw, "最近一周")
	if err != nil {
		return "", err
	}
	for _, f := range []struct {
		name string
		rows []map[string]string
	}{{"所有时间听歌排行.csv", all}, {"最近一周听歌排行.csv", week}, {"听歌排行汇总.csv", append(append([]map[string]string{}, all...), week...)}} {
		if err := writeCSV(filepath.Join(dir, f.name), rankFields, f.rows, true); err != nil {
			return "", err
		}
	}
	at := isoLocal(time.Now().UnixMilli())
	if err := writeJSON(filepath.Join(dir, "听歌排行原始数据.json"), map[string]any{
		"导出时间": at, "用户UID": uid, "昵称": nickname,
		"说明":       "user/record 听歌排行；通常每个时段最多前100首，不是完整逐次听歌历史。",
		"所有时间_条目数": len(allRaw), "最近一周_条目数": len(weekRaw),
		"所有时间排行_原始数据": allRaw, "最近一周排行_原始数据": weekRaw,
	}); err != nil {
		return "", err
	}
	notes := []string{
		"网易云音乐｜听歌排行导出说明",
		"账号：" + nickname + "（UID：" + uid + "）",
		"导出时间：" + at,
		fmt.Sprintf("所有时间：%d 首", len(all)),
		fmt.Sprintf("最近一周：%d 首", len(week)),
		"",
		"重要限制：user/record 获取的是榜单，不是完整逐次听歌日志。",
		"网易云一般只公开各时段排名前 100 首歌曲；接口不提供可用的 offset 分页。",
		"播放次数 playCount 为网易云对该时段该歌曲的统计值，不代表歌曲出现于所有设备的完整历史日志。",
		"“个人热度分 score”是平台给出的评分，并非播放次数。",
		"最近一周的具体统计窗口由网易云平台决定；不应自动解释为最近168小时。",
		"重复运行会更新本目录中的文件；原有评论/歌单备份不受影响。",
	}
	if err := writeText(filepath.Join(dir, "导出说明.txt"), strings.Join(notes, "\n")+"\n", true); err != nil {
		return "", err
	}
	j.logf("完成：所有时间 %d 首，最近一周 %d 首", len(all), len(week))
	if len(all) >= 100 || len(week) >= 100 {
		j.logf("提示：已到约 100 首的榜单上限，不能当作全部听歌历史")
	}
	return dir, nil
}

// ---- 歌单 ----

// allPlaylists returns every playlist of user/playlist, made and saved.
func (j *job) allPlaylists(uid string) ([]map[string]any, error) {
	const size = 100
	seen := map[string]bool{}
	var out []map[string]any
	for page, offset := 1, 0; page <= 1000; page, offset = page+1, offset+size {
		data, err := j.get("/api/user/playlist", map[string]any{"uid": uid, "limit": size, "offset": offset, "includeVideo": true})
		if err != nil {
			return nil, err
		}
		list, ok := arr(data["playlist"])
		if !ok {
			return nil, fail("歌单列表不存在，请检查登录或接口版本")
		}
		added := 0
		for _, v := range list {
			p := obj(v)
			id := str(p["id"])
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, p)
			added++
		}
		j.logf("歌单列表第 %d 页：%d 条，累计 %d 个", page, len(list), len(out))
		more, hasMore := data["more"].(bool)
		if len(list) == 0 || (hasMore && !more) || (len(list) < size && !more) {
			return out, nil
		}
		if added == 0 {
			return nil, fail("分页没有返回新歌单，已停止以避免无限循环；之前的结果没有被覆盖")
		}
		if err := j.sleep(350 * time.Millisecond); err != nil {
			return nil, err
		}
	}
	return nil, fail("歌单分页超过 1000 页的保护上限")
}

// owner is the UID of who made p, or "" when it does not say.
func owner(p map[string]any) string {
	if c, ok := p["creator"].(map[string]any); ok {
		if id := str(c["userId"]); id != "" {
			return id
		}
	}
	return str(p["userId"])
}

func (j *job) subscribed(dir string) (string, error) {
	uid, _, err := j.account()
	if err != nil {
		return "", err
	}
	all, err := j.allPlaylists(uid)
	if err != nil {
		return "", err
	}
	if len(all) == 0 {
		return "", fail("接口返回 0 个歌单，没有覆盖之前的结果")
	}
	var names, unresolved []string
	for _, p := range all {
		name := orWord(str(p["name"]), "（无名称）")
		switch o := owner(p); {
		case o != "":
			// user/playlist has both: one someone else made was saved.
			if o != uid {
				names = append(names, name)
			}
		case p["subscribed"] == true:
			names = append(names, name)
		default:
			unresolved = append(unresolved, orWord(str(p["name"]), orWord(str(p["id"]), "（无名称）")))
		}
	}
	text := strings.Join(names, "\n")
	if len(names) > 0 {
		text += "\n"
	}
	if err := writeText(filepath.Join(dir, "收藏的歌单名称.txt"), text, true); err != nil {
		return "", err
	}
	rows := make([]map[string]string, len(names))
	for i, n := range names {
		rows[i] = map[string]string{"歌单名称": n}
	}
	if err := writeCSV(filepath.Join(dir, "收藏的歌单名称.csv"), []string{"歌单名称"}, rows, true); err != nil {
		return "", err
	}
	warn := filepath.Join(dir, "需要人工核对的歌单.txt")
	if len(unresolved) > 0 {
		writeText(warn, "以下歌单缺少创建者信息，无法确认是否收藏：\n"+strings.Join(unresolved, "\n")+"\n", true)
		j.logf("有 %d 个歌单无法确认创建者，见「需要人工核对的歌单.txt」", len(unresolved))
	} else {
		os.Remove(warn)
	}
	j.logf("完成：全部歌单 %d 个；收藏的他人歌单 %d 个", len(all), len(names))
	return dir, nil
}

var playlistColumns = []string{"歌单名称", "歌单ID", "歌单歌曲数", "本次导出条数", "未获取歌曲资料条数", "歌单创建时间", "歌单更新时间", "隐私标记", "歌单描述", "歌单链接"}
var songColumns = []string{"歌单名称", "歌单ID", "歌单内序号", "歌曲名称", "歌手", "专辑", "时长", "歌曲ID", "歌曲链接", "歌单链接", "专辑ID", "是否获取到歌曲资料"}

const trackPage = 200

type cached struct {
	Signature json.RawMessage            `json:"signature"`
	Chunks    map[string]json.RawMessage `json:"chunks"`
}

type record struct {
	pos  int
	id   string
	song map[string]any // nil: NetEase gave nothing for it
	// carried is song from the backup before, NetEase giving nothing of
	// it now: taken down, or hidden (fork).
	carried bool
}

func (j *job) onePlaylist(summary map[string]any, cacheDir string) (map[string]any, []record, int, error) {
	pid := str(summary["id"])
	detail, err := j.get("/api/v6/playlist/detail", map[string]any{"id": pid, "n": 100000, "s": 8})
	if err != nil {
		return nil, nil, 0, err
	}
	pl, ok := detail["playlist"].(map[string]any)
	if !ok {
		return nil, nil, 0, fail("歌单 %s 的详情里没有 playlist", pid)
	}
	var ids []string
	tids, hasIDs := arr(pl["trackIds"])
	for _, v := range tids {
		if id := str(obj(v)["id"]); id != "" {
			ids = append(ids, id)
		}
	}
	countF, _ := num(pl["trackCount"])
	if countF == 0 {
		countF, _ = num(summary["trackCount"])
	}
	count := int(countF)

	if !hasIDs {
		j.logf("  注意：详情里没有 trackIds，只能用详情附带的曲目，可能不完整")
		tracks, _ := arr(pl["tracks"])
		var recs []record
		for _, v := range tracks {
			s := obj(v)
			if id := str(s["id"]); id != "" {
				recs = append(recs, record{pos: len(recs) + 1, id: id, song: s})
			}
		}
		return pl, recs, count, nil
	}
	if len(ids) != count {
		j.logf("  注意：trackIds=%d、trackCount=%d，将逐项保留已知歌曲 ID", len(ids), count)
	}

	// The cache holds while the playlist's songs are the same.
	stamp := orWord(str(pl["trackUpdateTime"]), str(pl["updateTime"]))
	sig, _ := json.Marshal([]any{stamp, count, ids})
	cacheFile := filepath.Join(cacheDir, pid+".json")
	state := cached{Signature: sig, Chunks: map[string]json.RawMessage{}}
	if !j.refresh {
		if b, err := os.ReadFile(cacheFile); err == nil {
			var old cached
			if json.Unmarshal(b, &old) == nil && string(old.Signature) == string(sig) && old.Chunks != nil {
				state = old
			}
		}
	}

	byID := map[string]map[string]any{}
	for off := 0; off < len(ids); off += trackPage {
		key := strconv.Itoa(off)
		if _, ok := state.Chunks[key]; !ok {
			end := min(off+trackPage, len(ids))
			c := make([]string, 0, end-off)
			for _, id := range ids[off:end] {
				c = append(c, `{"id":`+id+`}`)
			}
			data, err := j.get("/api/v3/song/detail", map[string]any{"c": "[" + strings.Join(c, ",") + "]"})
			if err != nil {
				return nil, nil, 0, err
			}
			songs, ok := arr(data["songs"])
			if !ok {
				return nil, nil, 0, fail("歌单 %s 在第 %d 首起，接口没有返回 songs 列表", pid, off+1)
			}
			if len(songs) == 0 {
				return nil, nil, 0, fail("歌单 %s 在第 %d 首起返回了空列表，不当作完整备份", pid, off+1)
			}
			b, _ := json.Marshal(songs)
			state.Chunks[key] = b
			if b, err := json.Marshal(state); err == nil {
				writeAtomic(cacheFile, b)
			}
			if err := j.sleep(450 * time.Millisecond); err != nil {
				return nil, nil, 0, err
			}
		}
		v, _ := decode(state.Chunks[key])
		list, _ := arr(v)
		for _, s := range list {
			if m := obj(s); str(m["id"]) != "" {
				byID[str(m["id"])] = m
			}
		}
		j.logf("  歌曲分页：%d/%d", min(off+trackPage, len(ids)), len(ids))
	}
	// A song NetEase took down keeps its place and ID: nothing goes
	// missing quietly.
	recs := make([]record, len(ids))
	for i, id := range ids {
		recs[i] = record{pos: i + 1, id: id, song: byID[id]}
	}
	return pl, recs, count, nil
}

func songRow(pl map[string]any, r record) map[string]string {
	s := r.song
	if s == nil {
		s = map[string]any{}
	}
	album := obj(s["al"])
	if len(album) == 0 {
		album = obj(s["album"])
	}
	dur := ""
	d, ok := num(s["dt"])
	if !ok {
		d, ok = num(s["duration"])
	}
	if ok {
		secs := int64(d) / 1000
		dur = fmt.Sprintf("%d:%02d", secs/60, secs%60)
	}
	got := "否（可能下架/隐藏）"
	switch {
	case r.carried:
		got = "否（可能下架/隐藏），沿用上次导出的资料"
	case r.song != nil:
		got = "是"
	}
	pid := str(pl["id"])
	return map[string]string{
		"歌单名称": str(pl["name"]), "歌单ID": pid, "歌单内序号": strconv.Itoa(r.pos),
		"歌曲名称": str(s["name"]), "歌手": artists(s), "专辑": str(album["name"]), "时长": dur,
		"歌曲ID": r.id, "歌曲链接": "https://music.163.com/#/song?id=" + r.id,
		"歌单链接": "https://music.163.com/#/playlist?id=" + pid,
		"专辑ID": str(album["id"]), "是否获取到歌曲资料": got,
	}
}

func (j *job) playlists(out string) (string, error) {
	uid, nickname, err := j.account()
	if err != nil {
		return "", err
	}
	j.logf("正在读取所有歌单及创建者……")
	all, err := j.allPlaylists(uid)
	if err != nil {
		return "", err
	}
	var owned []map[string]any
	var unknown []string
	for _, p := range all {
		switch o := owner(p); o {
		case "":
			unknown = append(unknown, orWord(str(p["name"]), str(p["id"])))
		case uid:
			owned = append(owned, p)
		}
	}
	j.logf("共 %d 个歌单；自己创建 %d 个；创建者不明 %d 个", len(all), len(owned), len(unknown))
	if len(all) == 0 {
		return "", fail("接口返回 0 个歌单。为免覆盖旧的备份，已停止")
	}
	if len(owned) == 0 {
		return "", fail("没有认出自己创建的歌单。为免覆盖旧的备份，已停止")
	}
	cacheDir := filepath.Join(out, "_断点续传")
	perDir := filepath.Join(out, "每个歌单单独CSV")
	for _, d := range []string{cacheDir, perDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}
	var pRows, sRows []map[string]string
	var details []map[string]any
	var failures []string
	broken := 0 // playlists not got at all, of those in failures
	// The summaries of this run go to a folder of their own as it goes,
	// and over the backup only once whole (fork, after the review of
	// build-21: a second export whose details failed, or that was stopped,
	// had replaced a whole backup with an empty one). The playlists' own
	// files, each written once got, and the cache, are as before.
	stage := filepath.Join(cacheDir, "本次进度")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		return "", err
	}
	save := func(dir string) error {
		if err := writeCSV(filepath.Join(dir, "所有歌单.csv"), playlistColumns, pRows, true); err != nil {
			return err
		}
		if err := writeCSV(filepath.Join(dir, "所有歌曲.csv"), songColumns, sRows, true); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(dir, "歌单备份.json"), map[string]any{
			"导出时间": isoLocal(time.Now().UnixMilli()), "昵称": nickname,
			"歌单数": len(pRows), "歌曲条目数": len(sRows), "歌单": details,
			"失败记录": nonNil(failures), "归属信息不明的歌单": nonNil(unknown),
		}); err != nil {
			return err
		}
		var notes []string
		if len(unknown) > 0 {
			notes = append(notes, "以下歌单缺少创建者信息，为避免错误归类没有导出：\n"+strings.Join(unknown, "\n"))
		}
		if len(failures) > 0 {
			notes = append(notes, "以下歌单获取失败或不完整，已保存其他歌单的结果；修复后重新导出即可继续：\n"+strings.Join(failures, "\n"))
		}
		warn := filepath.Join(dir, "注意_导出不完整.txt")
		if len(notes) > 0 {
			return writeText(warn, strings.Join(notes, "\n\n"), false)
		}
		os.Remove(warn)
		return nil
	}
	_, statErr := os.Stat(filepath.Join(out, "歌单备份.json"))
	hadBackup := statErr == nil
	// What the backup before says of each song, for those NetEase gives
	// nothing of now: what a backup is for (fork).
	before := backedUpSongs(filepath.Join(out, "歌单备份.json"))
	carriedAll := 0

	for i, p := range owned {
		pid := str(p["id"])
		name := orWord(str(p["name"]), "歌单_"+pid)
		j.logf("[%d/%d] %s", i+1, len(owned), name)
		pl, recs, count, err := j.onePlaylist(p, cacheDir)
		if err != nil {
			if errors.Is(err, ErrStopped) || j.ctx.Err() != nil {
				save(stage)
				j.logf("已停止；上次完整的汇总备份没有改动")
				return out, ErrStopped
			}
			failures = append(failures, fmt.Sprintf("%s (ID=%s)：%v", name, pid, err))
			broken++
			j.logf("  [未完成] %v", err)
			if err := save(stage); err != nil {
				return "", err
			}
			continue
		}
		merged := map[string]any{}
		for k, v := range p {
			merged[k] = v
		}
		for k, v := range pl {
			merged[k] = v
		}
		carried := 0
		for k := range recs {
			if recs[k].song == nil {
				if song := before[recs[k].id]; song != nil {
					recs[k].song, recs[k].carried = song, true
					carried++
				}
			}
		}
		carriedAll += carried
		rows := make([]map[string]string, len(recs))
		missing := 0
		songs := make([]map[string]any, len(recs))
		for k, r := range recs {
			rows[k] = songRow(merged, r)
			if r.song == nil {
				missing++
			}
			songs[k] = map[string]any{"序号": r.pos, "歌曲ID": r.id, "歌曲资料": r.song}
			if r.carried {
				songs[k]["资料来源"] = "上次导出（网易云这次没有给出，可能已下架或隐藏）"
			}
		}
		pRows = append(pRows, map[string]string{
			"歌单名称": name, "歌单ID": pid, "歌单歌曲数": strconv.Itoa(count), "本次导出条数": strconv.Itoa(len(rows)),
			"未获取歌曲资料条数": strconv.Itoa(missing), "歌单创建时间": localStamp(merged["createTime"]),
			"歌单更新时间": localStamp(merged["updateTime"]), "隐私标记": str(merged["privacy"]),
			"歌单描述": str(merged["description"]), "歌单链接": "https://music.163.com/#/playlist?id=" + pid,
		})
		sRows = append(sRows, rows...)
		if err := writeCSV(filepath.Join(perDir, fileName(name, pid)), songColumns, rows, true); err != nil {
			return "", err
		}
		details = append(details, map[string]any{"歌单资料": merged, "歌曲": songs})
		if missing > 0 || len(rows) != count {
			failures = append(failures, fmt.Sprintf("%s (ID=%s)：标称 %d，保留 %d，歌曲资料缺失 %d", name, pid, count, len(rows), missing))
		}
		j.logf("  已处理 %d 首；缺少歌曲资料 %d 首", len(rows), missing)
		if carried > 0 {
			j.logf("  其中 %d 首网易云这次没有给出资料，沿用了上次导出的", carried)
		}
		if err := save(stage); err != nil {
			return "", err
		}
	}
	j.logf("导出歌单 %d/%d 个；歌曲记录 %d 条", len(pRows), len(owned), len(sRows))
	switch {
	case len(pRows) == 0:
		// Not one got: the backup there was stays.
		return out, fail("%d 个歌单都没有获取到，上次的汇总备份保持不变；稍后再导出一次即可", len(owned))
	case broken > 0 && hadBackup:
		// Some not got at all: the backup there was, whole, stays, and
		// this run's waits in the cache's folder, for the next to finish.
		j.logf("有 %d 个歌单没有获取到，上次的汇总备份保持不变；这次的结果在「_断点续传/本次进度」，再导出一次会接着取", broken)
		return out, fail("%d 个歌单没有获取到，上次的汇总备份保持不变；再导出一次会接着取，已获取的不会重新抓取", broken)
	}
	// Whole, or the first backup there is: it goes in place, all three of
	// its files, unless one is held open, as by Excel, which would have
	// one replaced and not another (fork).
	for _, name := range []string{"所有歌单.csv", "所有歌曲.csv", "歌单备份.json"} {
		if held(filepath.Join(out, name)) {
			save(stage)
			return out, fail("「%s」正被其他程序打开（可能是 Excel），关掉后再导出一次；上次的备份没有改动，这次的结果在「_断点续传/本次进度」", name)
		}
	}
	if err := save(out); err != nil {
		return "", err
	}
	if carriedAll > 0 {
		j.logf("共有 %d 首歌网易云这次没有给出资料，沿用了上次导出的", carriedAll)
	}
	os.RemoveAll(stage)
	if len(failures) > 0 || len(unknown) > 0 {
		j.logf("有未完成的条目，详见「注意_导出不完整.txt」；再导出一次可以继续，已缓存的不会重新抓取")
	}
	return out, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// backedUpSongs is what the backup at path says of each song, by its ID;
// none if there is none, or it cannot be read.
func backedUpSongs(path string) map[string]map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var backup struct {
		Playlists []struct {
			Songs []struct {
				ID   any            `json:"歌曲ID"`
				Song map[string]any `json:"歌曲资料"`
			} `json:"歌曲"`
		} `json:"歌单"`
	}
	if json.Unmarshal(b, &backup) != nil {
		return nil
	}
	songs := map[string]map[string]any{}
	for _, p := range backup.Playlists {
		for _, s := range p.Songs {
			if id := str(s.ID); id != "" && len(s.Song) > 0 {
				songs[id] = s.Song
			}
		}
	}
	return songs
}

// held is whether the file at path is open in another program that keeps
// others from writing it, as Excel does a CSV it shows; not if it is not
// there.
func held(path string) bool {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return !os.IsNotExist(err)
	}
	f.Close()
	return false
}
