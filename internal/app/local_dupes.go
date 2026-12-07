package app

import (
	"fmt"
	"path/filepath"
	"regexp"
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

// localDupes is the dialog of what was found, as it was opened.
type localDupes struct {
	open   bool
	groups []dupGroup
	scroll ui.ScrollState
}

// dupGroup is files that may be one song.
type dupGroup struct {
	title, artist string
	items         []download.Item
}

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
	first := map[string]int{}
	join := func(key string, i int) {
		if j, ok := first[key]; ok {
			parent[find(i)] = find(j)
		} else {
			first[key] = i
		}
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
			join("name\x00"+title+"\x00"+artist, i)
		}
		if id := idOf(it); id > 0 {
			join(fmt.Sprintf("id\x00%d", id), i)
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
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].title != groups[j].title {
			return groups[i].title < groups[j].title
		}
		return groups[i].items[0].Path < groups[j].items[0].Path
	})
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
	if len(groups) == 0 {
		a.say("dupes", "没有发现疑似重复的歌曲")
		return
	}
	a.dupes = localDupes{open: true, groups: groups}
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
			files := 0
			for _, g := range d.groups {
				files += len(g.items)
			}
			dialogHeader(c, ink, "疑似重复的歌曲", fmt.Sprintf("%d 组，共 %d 个文件", len(d.groups), files), func() { d.open = false })
			ui.Text(c, "歌名和第一位歌手相同（忽略文件名末尾的 (1)、(2)、副本），或者对应同一首网易云歌曲的文件。点文件可复制文件名，再到文件夹里搜索；Cloudy 不会删除任何文件。").
				FontSize(12).TextColor(ink.muted).Margin(0, 28, 10, 28)
			ui.Scroll(c.Key("dupes-list")).Grow(1).Shrink(1).TrackScroll(&d.scroll).Padding(0, 20, 4, 20).Children(func() {
				for gi, g := range d.groups {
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
					if gi < len(d.groups)-1 {
						ui.Box(c.Key(fmt.Sprintf("g%d-line", gi))).Height(1).Background(ink.line).Margin(8, 10, 8, 10)
					}
				}
			})
			dialogFooter(c, func() {
				if settingButton(c.Key("dupes-copy"), ink, "复制全部列表", iconCopy, false, false).Clicked() {
					copyText(dupesText(d.groups))
					a.toast = "已复制全部疑似重复的歌曲"
				}
				ui.Spacer(c)
				if primaryButton(c.Key("dupes-done"), "完成", iconCheck, a.pal, false).Clicked() {
					d.open = false
				}
			})
		})
	})
}
