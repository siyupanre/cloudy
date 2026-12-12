package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/netease"
)

// A file of the local music, from another app say, is known as a NetEase
// song once it is matched (fork): by 匹配本地音乐, a match table, or by
// hand, 匹配歌曲信息. It then plays as that song: NetEase's lyrics, its
// comments, its menu; what its tags say of it is kept, and what they lack,
// a cover say, is NetEase's (matchedFile, as the downloads folder does).
// 还原歌曲信息 takes the match back, and no matching gives it another.
//
// Songs of the local music can also be pinned: they list first, the last
// pinned at the top, so that playing the page, and its cover, start there.

// matchedInfo is what NetEase says of the song a file was matched to.
type matchedInfo struct {
	Name     string           `json:"name"`
	Artists  []netease.Artist `json:"artists,omitempty"`
	Album    netease.Album    `json:"album"`
	Alias    []string         `json:"alias,omitempty"`
	Trans    []string         `json:"trans,omitempty"`
	Duration int64            `json:"duration,omitempty"`
}

func infoOf(t netease.Track) *matchedInfo {
	return &matchedInfo{Name: t.Name, Artists: t.Artists, Album: t.Album, Alias: t.Alias, Trans: t.Trans, Duration: t.Duration}
}

func (m *matchedInfo) track(id int64) netease.Track {
	return netease.Track{ID: id, Name: m.Name, Artists: m.Artists, Album: m.Album, Alias: m.Alias, Trans: m.Trans, Duration: m.Duration}
}

// libTrack is the file of it as the page lists it and the player queues it:
// the song it was matched to, if it was.
func (a *app) libTrack(it download.Item) netease.Track {
	tr := it.Track
	if tr.ID <= 0 {
		if e, ok := a.localMatchOf(it.Path, it.Size); ok && e.Song != nil {
			tr = matchedFile(tr, e.Song.track(e.ID))
			if namedByFile(it) {
				// Its title and artist were only its file's name, maybe the
				// wrong way round: NetEase's say what it is.
				tr.Name, tr.Artists = e.Song.Name, e.Song.Artists
			}
		}
	}
	tr.LocalPath, tr.Privilege, tr.Fee, tr.ProgramID, tr.Reason = it.Path, nil, 0, 0, ""
	return tr
}

// refreshLocalTracks lists the local music again, as matched and pinned now.
func (a *app) refreshLocalTracks() {
	a.setLibrary(a.lib.items)
	a.redraw()
}

// pinFirst puts the pinned files of items first, the last pinned at the top.
func (a *app) pinFirst(items []download.Item) {
	if len(a.settings.LocalPinned) == 0 {
		return
	}
	rank := make(map[string]int, len(a.settings.LocalPinned))
	for i, p := range a.settings.LocalPinned {
		rank[downloadPathKey(p)] = i
	}
	sort.SliceStable(items, func(i, j int) bool {
		ri, pi := rank[downloadPathKey(items[i].Path)]
		rj, pj := rank[downloadPathKey(items[j].Path)]
		if pi != pj {
			return pi
		}
		return pi && ri < rj
	})
}

// pinned reports whether the file at path is pinned.
func (a *app) pinned(path string) bool {
	key := downloadPathKey(path)
	return slices.ContainsFunc(a.settings.LocalPinned, func(p string) bool { return downloadPathKey(p) == key })
}

// setPinned pins the file at path, at the top, or takes its pin away.
func (a *app) setPinned(path string, on bool) {
	key := downloadPathKey(path)
	a.settings.LocalPinned = slices.DeleteFunc(a.settings.LocalPinned, func(p string) bool { return downloadPathKey(p) == key })
	if on {
		a.settings.LocalPinned = append([]string{path}, a.settings.LocalPinned...)
	}
	// Files gone from the library take their pins with them.
	if len(a.lib.items) > 0 {
		have := map[string]bool{}
		for _, it := range a.lib.items {
			have[downloadPathKey(it.Path)] = true
		}
		a.settings.LocalPinned = slices.DeleteFunc(a.settings.LocalPinned, func(p string) bool { return !have[downloadPathKey(p)] })
	}
	a.changed()
	a.refreshLocalTracks()
	if on {
		a.toast = "已置顶"
	} else {
		a.toast = "已取消置顶"
	}
}

// libItem is the library's file at path, if it is one.
func (a *app) libItem(path string) (download.Item, bool) {
	if path == "" {
		return download.Item{}, false
	}
	key := downloadPathKey(path)
	for _, it := range a.lib.items {
		if downloadPathKey(it.Path) == key {
			return it, true
		}
	}
	return download.Item{}, false
}

// libFileActions are the rows of the menu of a song of the local music:
// matching it, or taking its match back, and pinning it.
func (a *app) libFileActions(tr netease.Track) []menuAction {
	if a.route.page != pageLocal {
		return nil
	}
	it, ok := a.libItem(tr.LocalPath)
	if !ok {
		return nil
	}
	var acts []menuAction
	if it.Track.ID <= 0 {
		if _, matched := a.localMatchOf(it.Path, it.Size); matched {
			acts = append(acts, menuAction{label: "还原歌曲信息", icon: iconBack, do: func() { a.undoLocalMatch(it) }})
		} else {
			acts = append(acts, menuAction{label: "匹配歌曲信息…", icon: iconSearch, do: func() { a.openInfoMatch(it) }})
		}
	}
	if a.pinned(it.Path) {
		acts = append(acts, menuAction{label: "取消置顶", icon: iconPin, do: func() { a.setPinned(it.Path, false) }})
	} else {
		acts = append(acts, menuAction{label: "置顶", icon: iconPin, do: func() { a.setPinned(it.Path, true) }})
	}
	return acts
}

// undoLocalMatch takes back what the file of it was matched to: it shows
// as its tags say again, and no matching gives it another song.
func (a *app) undoLocalMatch(it download.Item) {
	a.loadLocalMatches()
	was, had := a.lmatch.found[it.Path]
	a.lmatch.found[it.Path] = localMatchEntry{Size: it.Size, At: time.Now().Unix(), By: matchUndone}
	if a.saveLocalMatches() != nil {
		a.putMatchBack(it.Path, was, had)
		a.toast = "无法保存，歌曲信息没有还原"
		return
	}
	a.refreshLocalTracks()
	a.toast = "已还原歌曲信息：" + it.Track.Name
}

// putMatchBack has the file at path matched as it was, its new match not
// kept (fork).
func (a *app) putMatchBack(path string, was localMatchEntry, had bool) {
	if had {
		a.lmatch.found[path] = was
	} else {
		delete(a.lmatch.found, path)
	}
}

// setLocalMatch matches the file of it to song, as the listener chose.
func (a *app) setLocalMatch(it download.Item, song netease.Track) {
	a.loadLocalMatches()
	was, had := a.lmatch.found[it.Path]
	a.lmatch.found[it.Path] = localMatchEntry{ID: song.ID, Size: it.Size, At: time.Now().Unix(), By: matchByHand, Song: infoOf(song)}
	if a.saveLocalMatches() != nil {
		a.putMatchBack(it.Path, was, had)
		a.toast = "无法保存，没有匹配"
		return
	}
	a.refreshLocalTracks()
	a.toast = "已匹配：" + song.Name + " - " + song.ArtistNames()
}

// fillMatchInfo asks NetEase, once, what it says of the songs files were
// matched to before what it says was kept.
func (a *app) fillMatchInfo() {
	if a.lmatch.filled {
		return
	}
	a.lmatch.filled = true
	var ids []int64
	for _, e := range a.lmatch.found {
		if e.ID > 0 && e.Song == nil && !slices.Contains(ids, e.ID) {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	go func() {
		songs, err := netease.SongDetails(ids)
		if err != nil && len(songs) == 0 {
			a.post(func() { a.lmatch.filled = false }) // the next listing asks again
			return
		}
		a.post(func() {
			by := map[int64]netease.Track{}
			for _, s := range songs {
				by[s.ID] = s
			}
			for path, e := range a.lmatch.found {
				if s, ok := by[e.ID]; ok && e.Song == nil {
					e.Song = infoOf(s)
					a.lmatch.found[path] = e
				}
			}
			a.saveLocalMatches()
			a.refreshLocalTracks()
		})
	}()
}

// infoMatch is the dialog that matches a file by hand: NetEase searched by
// its title and artist, or whatever the listener types, a song chosen.
type infoMatch struct {
	open      bool
	item      download.Item
	query     string
	box       ui.Handle
	scroll    ui.ScrollState
	results   []netease.Track
	searching bool
	searched  bool
	err       string
	gen       int
}

// openInfoMatch opens the dialog for the file of it, searching at once.
func (a *app) openInfoMatch(it download.Item) {
	m := &a.infoMatch
	*m = infoMatch{open: true, item: it, gen: m.gen + 1}
	m.query = strings.TrimSpace(it.Track.Name)
	if ar := strings.TrimSpace(it.Track.ArtistNames()); ar != "" && ar != "未知歌手" {
		m.query = ar + " " + m.query
	}
	a.searchInfoMatch()
}

func (a *app) searchInfoMatch() {
	m := &a.infoMatch
	q := strings.TrimSpace(m.query)
	if q == "" {
		return
	}
	m.gen++
	gen := m.gen
	m.searching, m.err = true, ""
	go func() {
		found, err := searchSongs(q, 30)
		a.post(func() {
			if gen != m.gen {
				return
			}
			m.searching, m.searched, m.results, m.scroll = false, true, found, ui.ScrollState{}
			if err != nil {
				m.err = "搜索失败：" + err.Error()
			}
			a.redraw()
		})
	}()
	a.redraw()
}

// infoMatchDialog lists what NetEase found, each with how far it runs from
// the file, to choose the song it is.
func (a *app) infoMatchDialog(c *ui.Context) {
	m := &a.infoMatch
	ink := a.inkOn(false)
	w, h := c.Size()
	a.dialog(c, "info-match", 0.35, &m.open, func(panel ui.Element) {
		panel.Width(min(600, w-80)).Height(min(640, h-56)).TextColor(ink.text)
		a.dialogPane(panel, 26, false)
		panel.Children(func() {
			file := m.item.Track
			sub := filepath.Base(m.item.Path)
			if file.Duration > 0 {
				sub += " · " + clock(file.Length())
			}
			dialogHeader(c, ink, "匹配歌曲信息", sub, func() { m.open = false })
			ui.Text(c, "选中的歌会提供歌词、评论和文件缺少的封面等信息；文件本身不会被修改，随时可以在菜单里还原。").
				FontSize(12).TextColor(ink.muted).Margin(0, 28, 10, 28)
			field := ui.Row(c).Height(34).PaddingX(12).Gap(7).Radius(999).AlignItems(ui.Center).Margin(0, 28, 10, 28)
			if c.Focused(m.box) {
				field.Background(a.pal.bg).Shadow(0, 0, 0, 3, a.pal.accent.Alpha(0.25)).Border(1, a.pal.accent.Alpha(0.6))
			} else {
				field.Background(ink.hover).Border(1, ink.line)
			}
			field.Children(func() {
				ui.Icon(c, iconSearch).Size(13, 13).TextColor(ink.muted)
				in := ui.TextInputBase(c.Key("info-query"), &m.query).Bind(&m.box).Grow(1).MinWidth(0).AutoFocus().
					Placeholder("歌名、歌手").FontSize(12.5).Label("搜索网易云歌曲")
				if in.Submitted() {
					a.searchInfoMatch()
				}
			})
			ui.Scroll(c.Key("info-results")).Grow(1).Shrink(1).TrackScroll(&m.scroll).Padding(0, 20, 4, 20).Children(func() {
				switch {
				case m.searching && len(m.results) == 0:
					ui.Text(c, "正在搜索…").FontSize(13).TextColor(ink.faint).Margin(24, 0, 0, 10)
				case m.err != "":
					ui.Text(c, m.err).FontSize(13).TextColor(ink.faint).Margin(24, 0, 0, 10)
				case m.searched && len(m.results) == 0:
					ui.Text(c, "没有找到，换个关键词试试（例如只输入歌名）").FontSize(13).TextColor(ink.faint).Margin(24, 0, 0, 10)
				}
				for i, s := range m.results {
					row := ui.ButtonBase(c.Key(fmt.Sprintf("r%d-%d", i, s.ID))).Height(56).PaddingX(10).Gap(10).Radius(14).
						AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(s.Name + " - " + s.ArtistNames())
					if row.Hovered() {
						row.Background(ink.hover)
					}
					row.Children(func() {
						a.cover(c, s.Album.PicURL, 80, 40, 8).Shrink(0)
						ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, s.Name).FontSize(13.5).FontWeight(600).SingleLine()
							meta := s.ArtistNames()
							if s.Album.Name != "" {
								meta += " · " + s.Album.Name
							}
							ui.Text(c, meta).FontSize(12).TextColor(ink.muted).SingleLine()
						})
						ui.Column(c).Shrink(0).AlignItems(ui.End).Gap(2).Children(func() {
							ui.Text(c, clock(s.Length())).FontSize(12).FontFeatures("tnum").TextColor(ink.muted)
							if note, close := lengthNote(file.Duration, s.Duration); note != "" {
								col := ink.faint
								if close {
									col = a.pal.accent
								}
								ui.Text(c, note).FontSize(11).TextColor(col)
							}
						})
					})
					if row.Clicked() {
						a.setLocalMatch(m.item, s)
						m.open = false
					}
				}
			})
			dialogFooter(c, func() {
				ui.Spacer(c)
				if settingButton(c.Key("info-cancel"), ink, "取消", nil, false, false).Clicked() {
					m.open = false
				}
				if primaryButton(c.Key("info-search"), "搜索", iconSearch, a.pal, m.searching || strings.TrimSpace(m.query) == "").Clicked() {
					a.searchInfoMatch()
				}
			})
		})
	})
}

// lengthNote says how a song's length compares with the file's: close,
// within 3 seconds, or how far apart.
func lengthNote(file, song int64) (string, bool) {
	if file <= 0 || song <= 0 {
		return "", false
	}
	d := max(file-song, song-file)
	if d <= 3000 {
		return "时长一致", true
	}
	return fmt.Sprintf("相差 %d 秒", (d+500)/1000), false
}
