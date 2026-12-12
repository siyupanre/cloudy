package app

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/download"
)

// 查找重复歌曲 (fork): files of the local music that may be one song, kept
// twice, in another format or quality, from another app, or as a copy the
// system named "(1)". Files are of one song when their titles, without such
// a mark at the end, and their first artists agree, or when they are known
// as one NetEase song. Nothing is deleted: the listener is shown the files,
// to copy their names and look in their folders.

// localDupes is the dialog of what was found, as it was opened: the groups
// to look at, and those the listener said are not one song (不是重复),
// which stay out until a file joins or leaves them.
type localDupes struct {
	open        bool
	groups      []dupGroup
	ignored     []dupGroup
	showIgnored bool
	scroll      ui.ScrollState
}

// dupKey names a group by its files: what 不是重复 keeps.
func dupKey(g dupGroup) string {
	keys := make([]string, len(g.items))
	for i, it := range g.items {
		keys[i] = downloadPathKey(it.Path)
	}
	sort.Strings(keys)
	sum := sha1.Sum([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:10])
}

// ignoreDupes keeps, or takes back, that the files of g are not one song.
func (a *app) ignoreDupes(g dupGroup, ignore bool) {
	key := dupKey(g)
	a.settings.DupesIgnored = slices.DeleteFunc(a.settings.DupesIgnored, func(k string) bool { return k == key })
	d := &a.dupes
	same := func(o dupGroup) bool { return dupKey(o) == key }
	if ignore {
		a.settings.DupesIgnored = append(a.settings.DupesIgnored, key)
		if n := len(a.settings.DupesIgnored); n > 1000 {
			a.settings.DupesIgnored = a.settings.DupesIgnored[n-1000:]
		}
		d.groups = slices.DeleteFunc(d.groups, same)
		d.ignored = append(d.ignored, g)
		a.toast = "已忽略：" + g.title
	} else {
		d.ignored = slices.DeleteFunc(d.ignored, same)
		d.groups = append(d.groups, g)
		sortDupGroups(d.groups)
		a.toast = "已恢复：" + g.title
	}
	if len(d.ignored) == 0 {
		d.showIgnored = false
	}
	a.changed()
}

// sortDupGroups puts groups in the order of their titles.
func sortDupGroups(groups []dupGroup) {
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].title != groups[j].title {
			return groups[i].title < groups[j].title
		}
		return groups[i].items[0].Path < groups[j].items[0].Path
	})
}

// dupGroup is files that may be one song.
type dupGroup struct {
	title, artist string
	items         []download.Item
}

// dupSlack is how far apart, in ms, files may run and be one song.
const dupSlack = 70 * 1000

// copyMark is what ends the name of a copy: (1), （2）, [3], - 副本, - Copy.
var copyMark = regexp.MustCompile(`(?i)(\s*[\(（\[]\s*\d{1,3}\s*[\)）\]]|\s*-\s*(副本|copy)(\s*[\(（]\d{1,3}[\)）])?)+$`)

// dupTitle is title without the marks of a copy at its end.
func dupTitle(title string) string {
	if t := strings.TrimSpace(copyMark.ReplaceAllString(title, "")); t != "" {
		return t
	}
	return title
}

// findLocalDuplicates groups the files of items that may be one song. idOf
// is the NetEase song a file is known as, 0 for none.
func findLocalDuplicates(items []download.Item, idOf func(download.Item) int64) []dupGroup {
	parent := make([]int, len(items))
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	// Files of a key are one song only as long as each other, near
	// enough: a minute and more apart, they are other recordings, as a
	// live or an extended one, or another song of the name. A group is
	// held to that from its shortest to its longest, not only file to file
	// (fork, after the review of build-21: 3, 4 and 5 minutes had made one
	// group, through the one between).
	shortest := make([]int64, len(items)) // of each group, by its root; 0 unknown
	longest := make([]int64, len(items))
	for i, it := range items {
		if d := it.Track.Duration; d > 0 {
			shortest[i], longest[i] = d, d
		}
	}
	join := func(i, j int) {
		ri, rj := find(i), find(j)
		if ri == rj {
			return
		}
		lo, hi := shortest[ri], longest[ri]
		if shortest[rj] > 0 && (lo == 0 || shortest[rj] < lo) {
			lo = shortest[rj]
		}
		if longest[rj] > hi {
			hi = longest[rj]
		}
		if lo > 0 && hi-lo >= dupSlack {
			return
		}
		parent[ri] = rj
		shortest[rj], longest[rj] = lo, hi
	}
	byKey := map[string][]int{}
	joinKey := func(key string, i int) {
		for _, j := range byKey[key] {
			join(i, j)
		}
		byKey[key] = append(byKey[key], i)
	}
	for i, it := range items {
		// Each way its name may be read: a file's name may be "title -
		// artist" as well as "artist - title" (local_names.go).
		for _, r := range nameReadings(it) {
			title := localFold(dupTitle(r.title))
			if title == "" || r.artist == "" && len(it.Track.Artists) > 0 && trackArtist(it.Track) != "" {
				continue // a reading without the artist it has
			}
			artist := ""
			if r.artist != "" {
				// The first of those a tag names together, as 甲/乙.
				names := localArtistNames(r.artist)
				artist = localFold(names[min(1, len(names)-1)])
			}
			joinKey("name\x00"+title+"\x00"+artist, i)
		}
		if id := idOf(it); id > 0 {
			joinKey(fmt.Sprintf("id\x00%d", id), i)
		}
	}
	members := map[int][]int{}
	for i := range items {
		r := find(i)
		members[r] = append(members[r], i)
	}
	var groups []dupGroup
	for _, ids := range members {
		if len(ids) < 2 {
			continue
		}
		g := dupGroup{}
		for _, i := range ids {
			g.items = append(g.items, items[i])
		}
		sort.Slice(g.items, func(i, j int) bool { return g.items[i].Path < g.items[j].Path })
		g.title = dupTitle(g.items[0].Track.Name)
		g.artist = g.items[0].Track.ArtistNames()
		groups = append(groups, g)
	}
	sortDupGroups(groups)
	return groups
}

// openDupes finds the duplicates of the local music and shows them.
func (a *app) openDupes() {
	a.loadLocalMatches()
	groups := findLocalDuplicates(a.lib.items, func(it download.Item) int64 {
		if it.Track.ID > 0 {
			return it.Track.ID
		}
		return a.localMatchFor(it.Path, it.Size)
	})
	ignored := map[string]bool{}
	for _, k := range a.settings.DupesIgnored {
		ignored[k] = true
	}
	d := localDupes{open: true}
	for _, g := range groups {
		if ignored[dupKey(g)] {
			d.ignored = append(d.ignored, g)
		} else {
			d.groups = append(d.groups, g)
		}
	}
	if len(groups) == 0 {
		a.say("dupes", "没有发现疑似重复的歌曲")
		return
	}
	a.dupes = d
	a.redraw()
}

// dupFileNote says what tells a file from the others: its format, size and
// length.
func dupFileNote(it download.Item) string {
	parts := []string{strings.ToUpper(strings.TrimPrefix(filepath.Ext(it.Path), "."))}
	if it.Size > 0 {
		parts = append(parts, sizeText(it.Size))
	}
	if it.Track.Duration > 0 {
		parts = append(parts, clock(it.Track.Length()))
	}
	return strings.Join(parts, " · ")
}

// dupesText is the groups as text, to paste and keep.
func dupesText(groups []dupGroup) string {
	var b strings.Builder
	for i, g := range groups {
		if i > 0 {
			b.WriteString("\r\n")
		}
		head := g.title
		if g.artist != "" {
			head += " - " + g.artist
		}
		fmt.Fprintf(&b, "%s（%d 个文件）\r\n", head, len(g.items))
		for _, it := range g.items {
			fmt.Fprintf(&b, "    %s    [%s]\r\n", it.Path, dupFileNote(it))
		}
	}
	return b.String()
}

// dupesDialog lists the files that may be one song, group by group: a
// press on a file copies its name, to search its folder with.
func (a *app) dupesDialog(c *ui.Context) {
	d := &a.dupes
	ink := a.inkOn(false)
	w, h := c.Size()
	a.dialog(c, "local-dupes", 0.35, &d.open, func(panel ui.Element) {
		panel.Width(min(680, w-80)).Height(min(680, h-56)).TextColor(ink.text)
		a.dialogPane(panel, 26, false)
		panel.Children(func() {
			list := d.groups
			if d.showIgnored {
				list = d.ignored
			}
			files := 0
			for _, g := range list {
				files += len(g.items)
			}
			sub := fmt.Sprintf("%d 组，共 %d 个文件", len(list), files)
			title := "疑似重复的歌曲"
			if d.showIgnored {
				title = "已忽略的"
			} else if len(d.ignored) > 0 {
				sub += fmt.Sprintf("（另有 %d 组已忽略）", len(d.ignored))
			}
			dialogHeader(c, ink, title, sub, func() { d.open = false })
			note := "歌名和第一位歌手相同（忽略文件名末尾的 (1)、(2)、副本），或者对应同一首网易云歌曲，且时长相差不到 70 秒的文件。点文件可复制文件名，再到文件夹里搜索；不是重复的，点“不是重复”以后就不再提示。Cloudy 不会删除任何文件。"
			if d.showIgnored {
				note = "你标为“不是重复”的组。点“恢复”重新提示；组里的文件有增减时也会重新提示。"
			}
			ui.Text(c, note).FontSize(12).TextColor(ink.muted).Margin(0, 28, 10, 28)
			ui.Scroll(c.Key("dupes-list")).Grow(1).Shrink(1).TrackScroll(&d.scroll).Padding(0, 20, 4, 20).Children(func() {
				if len(list) == 0 {
					ui.Text(c, "没有需要查看的疑似重复歌曲了").FontSize(13).TextColor(ink.faint).Margin(24, 0, 0, 10)
				}
				for gi, g := range list {
					head := g.title
					if g.artist != "" {
						head += " - " + g.artist
					}
					ui.Row(c.Key(fmt.Sprintf("g%d", gi))).Height(36).PaddingX(10).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, head).FontSize(13.5).FontWeight(600).SingleLine().Grow(1).Shrink(1).MinWidth(0)
						if iconButton(c.Key(fmt.Sprintf("copy-title-%d", gi)), iconCopy, 14, ink.muted, "复制歌名").Clicked() {
							copyText(g.title)
							a.toast = "已复制歌名：" + g.title
						}
						label := "不是重复"
						if d.showIgnored {
							label = "恢复"
						}
						if settingButton(c.Key(fmt.Sprintf("ignore-%d", gi)), ink, label, nil, false, false).Clicked() {
							ignore := !d.showIgnored
							a.post(func() { a.ignoreDupes(g, ignore) }) // not while the list is drawn
						}
					})
					for fi, it := range g.items {
						ui.Row(c.Key(fmt.Sprintf("g%d-f%d", gi, fi))).Gap(4).AlignItems(ui.Center).Children(func() {
							row := ui.ButtonBase(c.Key(fmt.Sprintf("file-%d-%d", gi, fi))).Grow(1).Shrink(1).MinWidth(0).Height(52).PaddingX(10).Radius(14).
								AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label("复制文件名 " + filepath.Base(it.Path)).
								Tooltip(it.Path)
							if row.Hovered() {
								row.Background(ink.hover)
							}
							row.Children(func() {
								ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, filepath.Base(it.Path)).FontSize(13).SingleLine()
									ui.Text(c, dupFileNote(it)+" · "+filepath.Dir(it.Path)).FontSize(11.5).TextColor(ink.muted).SingleLine()
								})
							})
							if row.Clicked() {
								copyText(filepath.Base(it.Path))
								a.toast = "已复制文件名：" + filepath.Base(it.Path)
							}
							if iconButton(c.Key(fmt.Sprintf("show-%d-%d", gi, fi)), iconFolder, 14, ink.muted, "在文件夹中显示").Clicked() {
								mygo.Shell.ShowItemInFolder(it.Path)
							}
						})
					}
					if gi < len(list)-1 {
						ui.Box(c.Key(fmt.Sprintf("g%d-line", gi))).Height(1).Background(ink.line).Margin(8, 10, 8, 10)
					}
				}
			})
			dialogFooter(c, func() {
				if settingButton(c.Key("dupes-copy"), ink, "复制全部列表", iconCopy, len(list) == 0, false).Clicked() {
					copyText(dupesText(list))
					a.toast = "已复制全部列表"
				}
				switch {
				case d.showIgnored:
					if settingButton(c.Key("dupes-back"), ink, "返回", nil, false, false).Clicked() {
						d.showIgnored, d.scroll = false, ui.ScrollState{}
					}
				case len(d.ignored) > 0:
					if settingButton(c.Key("dupes-ignored"), ink, fmt.Sprintf("已忽略 %d 组", len(d.ignored)), nil, false, false).Clicked() {
						d.showIgnored, d.scroll = true, ui.ScrollState{}
					}
				}
				ui.Spacer(c)
				if primaryButton(c.Key("dupes-done"), "完成", iconCheck, a.pal, false).Clicked() {
					d.open = false
				}
			})
		})
	})
}
