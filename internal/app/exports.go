package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"

	"netease-music-mygo/internal/export"
	"netease-music-mygo/internal/netease"
)

// exportState is the export of the listener's data (internal/export): one
// at a time, what it is doing, and how each kind last ended.
type exportState struct {
	kind     export.Kind // the one under way, "" for none
	cancel   context.CancelFunc
	progress string                 // its last word
	failed   map[export.Kind]string // how each last failed, until it is run again
	done     map[export.Kind]bool   // it finished since the app opened
}

// exportKinds are the exports offered, in their order, with what each does.
var exportKinds = []struct {
	kind export.Kind
	desc string
}{
	{export.Comments, "你发过的全部评论，并补上对应的歌名、歌手和专辑。中途停下，下次接着导"},
	{export.Rank, "所有时间与最近一周的听歌排行，各最多约 100 首"},
	{export.Playlists, "你创建的歌单和其中每一首歌，下架的歌也保留位置。中途停下，下次不会重复获取"},
	{export.Subscribed, "你收藏的其他人的歌单的名字"},
}

// runExport is the export, which tests swap: it needs the network.
var runExport = export.Run

func (a *app) exportFolder() string {
	if dir := strings.TrimSpace(a.settings.ExportFolder); dir != "" {
		return dir
	}
	return filepath.Join(filepath.Dir(a.downloadFolder()), "Cloudy 导出")
}

func (a *app) startExport(kind export.Kind) {
	if a.exports.kind != "" || a.profile == nil {
		return
	}
	if a.exports.failed == nil {
		a.exports.failed, a.exports.done = map[export.Kind]string{}, map[export.Kind]bool{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.exports.kind, a.exports.cancel, a.exports.progress = kind, cancel, "开始…"
	delete(a.exports.failed, kind)
	delete(a.exports.done, kind)
	dir := a.exportFolder()
	gen := a.accountGen
	go func() {
		_, err := runExport(ctx, kind, dir, export.Options{
			Call: netease.RawCall,
			Refused: func(err error) bool {
				var r *netease.RefusedError
				return errors.As(err, &r)
			},
			Log: func(s string) {
				netease.DiagNote("EXPORT %s", s)
				a.post(func() {
					if a.exports.kind == kind {
						a.exports.progress = strings.TrimSpace(s)
					}
				})
			},
		})
		a.post(func() {
			cancel()
			a.exports.kind, a.exports.cancel, a.exports.progress = "", nil, ""
			if gen != a.accountGen {
				return
			}
			var f *export.Failure
			switch {
			case err == nil:
				a.exports.done[kind] = true
				a.say("export", kind.Title()+"导出完成")
			case errors.Is(err, export.ErrStopped):
				a.say("export", "已停止；已获取的部分会保留，下次接着导")
			case errors.As(err, &f):
				a.exports.failed[kind] = f.Msg
			default:
				a.exports.failed[kind] = err.Error()
			}
		})
	}()
}

func (a *app) stopExport() {
	if a.exports.cancel != nil {
		a.exports.cancel()
		a.exports.progress = "正在停止…"
	}
}

func (a *app) pickExportFolder() {
	start := a.exportFolder()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            a.win,
			Title:             "选择导出文件夹",
			DefaultPath:       start,
			ButtonLabel:       "选择",
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 || paths[0] == "" {
			return
		}
		a.post(func() {
			if folderRoot(paths[0]) {
				a.say("export-folder", "请选一个文件夹，不要选整个磁盘")
				return
			}
			a.settings.ExportFolder = paths[0]
			a.changed()
		})
	}()
}

func (a *app) openExportFolder() {
	dir := a.exportFolder()
	err := os.MkdirAll(dir, 0o755)
	if err == nil {
		err = mygo.Shell.OpenPath(dir)
	}
	if err != nil {
		a.say("export-folder", "无法打开导出文件夹")
	}
}

// exportSettings are the rows of 导出我的数据, under storage.
func (a *app) exportSettings(k *settingsKit) {
	k.group("导出我的数据", func() {
		folder := a.exportFolder()
		k.row("导出位置", "导出文件夹："+folder+"\n评论、排行、歌单各放在其中的一个子文件夹里，表格可以直接用 Excel 打开", func() {
			k.menu("export-folder", "导出位置", shortPath(folder), []string{"在资源管理器中打开", "更改位置…"}, func(i int) {
				if i == 0 {
					a.openExportFolder()
				} else {
					a.pickExportFolder()
				}
			})
		})
		for _, e := range exportKinds {
			kind := e.kind
			r := settingRow{label: kind.Title(), desc: e.desc}
			busy := a.exports.kind != ""
			switch {
			case a.exports.kind == kind:
				r.desc, r.keep, r.tip = a.exports.progress, true, e.desc
			case a.exports.failed[kind] != "":
				r.desc, r.warn, r.tip = a.exports.failed[kind], true, e.desc
			case a.exports.done[kind]:
				r.desc, r.keep, r.tip = "已导出", true, e.desc
			}
			k.rowOf(r, func() {
				if a.exports.kind == kind {
					if k.button("export-stop-"+string(kind), "停止", nil, a.exports.cancel == nil, true).Clicked() {
						a.stopExport()
					}
					return
				}
				if k.button("export-"+string(kind), "导出", nil, busy || a.profile == nil, false).Clicked() {
					a.startExport(kind)
				}
			})
		}
	})
}
