package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/netease"
)

// The covers taken out of the listener's files, of the local music and of
// the downloads, are kept in a folder of their choosing (fork): by default
// Cloudy 封面 in the downloads folder, beside Cloudy 歌词, where they can see
// them, and no cleaning of the cache takes them. Moved, the files' covers
// are taken out again, into the new folder, as the folders are next read.

// coverFolder is where the covers of the listener's files are kept.
func (a *app) coverFolder() string {
	if dir := strings.TrimSpace(a.settings.CoverFolder); dir != "" {
		return dir
	}
	return filepath.Join(a.downloadFolder(), "Cloudy 封面")
}

// moveFolderInto moves what is in old into dir, the folder that took its
// place: by renaming it, if dir is not there yet, else file by file, old
// taken away once empty. Nothing is overwritten, nor lost: a file dir has
// too goes only if it is the same; another is kept beside it, as
// "name (旧).lrc" (fork, after the review of build-21: an .lrc of the
// listener's, edited, had been taken for the one there).
func moveFolderInto(old, dir string) {
	if old == "" || dir == "" || downloadPathKey(old) == downloadPathKey(dir) {
		return
	}
	if info, err := os.Stat(old); err != nil || !info.IsDir() {
		return
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if os.MkdirAll(filepath.Dir(dir), 0o755) == nil && os.Rename(old, dir) == nil {
			return
		}
	}
	entries, err := os.ReadDir(old)
	if err != nil || os.MkdirAll(dir, 0o755) != nil {
		return
	}
	conflicts := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		from, to := filepath.Join(old, e.Name()), filepath.Join(dir, e.Name())
		if _, err := os.Stat(to); err == nil {
			if sameFile(from, to) {
				os.Remove(from) // the same is there
				continue
			}
			to = keptBeside(to)
			if to == "" {
				continue // left where it is
			}
			conflicts++
		}
		os.Rename(from, to)
	}
	if conflicts > 0 {
		netease.DiagNote("MOVE %s: %d file(s) of the same name, other, kept as (旧)", filepath.Base(dir), conflicts)
	}
	os.Remove(old) // only if empty
}

// sameFile is whether the files at a and b hold the same; false if either
// cannot be read.
func sameFile(a, b string) bool {
	ia, err1 := os.Stat(a)
	ib, err2 := os.Stat(b)
	if err1 != nil || err2 != nil || ia.Size() != ib.Size() {
		return false
	}
	x, err1 := os.ReadFile(a)
	y, err2 := os.ReadFile(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}

// keptBeside is a name beside path no file has, for one of the same name
// kept: "name (旧).ext", "name (旧 2).ext"…; "" if none is free.
func keptBeside(path string) string {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext)
	for i := 1; i < 100; i++ {
		mark := " (旧)"
		if i > 1 {
			mark = fmt.Sprintf(" (旧 %d)", i)
		}
		p := stem + mark + ext
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			return p
		}
	}
	return ""
}

// moveSiblingFolders moves the cover and lyrics folders of the version
// before, beside the downloads folder, into it, where they are now, unless
// the listener chose folders of their own.
func (a *app) moveSiblingFolders() {
	parent := filepath.Dir(a.downloadFolder())
	var moves [][2]string
	if a.settings.CoverFolder == "" {
		moves = append(moves, [2]string{filepath.Join(parent, "Cloudy 封面"), a.coverFolder()})
	}
	if a.settings.LyricsFolder == "" {
		moves = append(moves, [2]string{filepath.Join(parent, "Cloudy 歌词"), a.lyricsFolder()})
	}
	go func() {
		for _, m := range moves {
			moveFolderInto(m[0], m[1])
		}
	}()
}

// setCoverFolder keeps dir, "" for the default, as the cover folder, and
// reads the folders again, for their covers to go there.
func (a *app) setCoverFolder(dir string) {
	a.settings.CoverFolder = dir
	a.changed()
	a.dl.artDir, a.lib.artDir = a.coverFolder(), a.coverFolder()
	if a.lib.loaded {
		a.scanLibraryLater()
	}
	if a.dl.loaded {
		a.loadDownloads(true)
	}
	a.redraw()
}

func (a *app) pickCoverFolder() {
	start := a.coverFolder()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.win,
			Title:             "选择封面文件夹",
			DefaultPath:       start,
			ButtonLabel:       "选择",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 || paths[0] == "" {
			return
		}
		a.post(func() {
			a.setCoverFolder(paths[0])
			a.toast = "封面会重新取出到新文件夹；旧文件夹里的可以删除"
		})
	}()
}

func (a *app) openCoverFolder() {
	dir := a.coverFolder()
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		err = mygo.Shell.OpenPath(dir)
	}
	if err != nil {
		a.say("cover-folder", "无法打开封面文件夹")
	}
}

// dropOldCovers takes away the folder name of the user data directory,
// where the covers were kept before the cover folder, once the folder they
// were of was read again and its covers are in the cover folder.
func (a *app) dropOldCovers(name string) {
	old := coverArtDir(name)
	now := a.libraryArt()
	if name == "download-covers" {
		now = a.dl.artDir
	}
	if old == "" || pathWithin(old, now) || pathWithin(now, old) {
		return
	}
	go func() {
		if _, err := os.Stat(old); err == nil {
			os.RemoveAll(old)
		}
	}()
}

// coverFolderRow is the row of the cover folder, under 本地音乐, beside the
// lyrics folder's.
func (a *app) coverFolderRow(k *settingsKit) {
	folder := a.coverFolder()
	actions := []string{"在资源管理器中打开", "更改位置…"}
	if a.settings.CoverFolder != "" {
		actions = append(actions, "恢复默认位置")
	}
	k.row("封面文件夹", "封面文件夹："+folder+"\n从本地音乐和下载的歌曲文件里取出的封面放在这里，不在缓存里，清理缓存不会删除；删掉了也会在下次扫描时重新取出", func() {
		k.menu("cover-folder", "封面文件夹", shortPath(folder), actions, func(i int) {
			switch i {
			case 0:
				a.openCoverFolder()
			case 1:
				a.pickCoverFolder()
			default:
				a.setCoverFolder("")
			}
		})
	})
}
