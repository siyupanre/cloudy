package app

import (
	"testing"

	"netease-music-mygo/internal/download"
	"netease-music-mygo/internal/netease"
)

// A song NetEase won't play that the listener kept from a month with VIP,
// its file converted from NCM and so without the song's ID, is found by its
// title, artist and length even with 优先播放本地同名歌曲 off, and is
// neither grey nor skipped; a song NetEase plays still streams then.
func TestUnplayableFromOwnFile(t *testing.T) {
	a := newTestApp()
	vip := netease.Track{ID: 9, Name: "赤と青", Artists: []netease.Artist{{Name: "古賀葵"}}, Duration: 238000, Fee: 1}
	free := netease.Track{ID: 10, Name: "かげくらべの唄", Artists: []netease.Artist{{Name: "大原ゆい子"}}, Duration: 273000}
	file := func(tr netease.Track, path string) download.Item {
		return download.Item{Track: netease.Track{ID: downloadFileID(path), Name: tr.Name, Artists: tr.Artists, Duration: tr.Duration + 300}, Path: path}
	}
	a.lib.items = []download.Item{file(vip, `D:\Music\赤と青.flac`), file(free, `D:\Music\かげくらべの唄.mp3`)}
	a.noteLocalFiles()
	if got := a.localFileFor(vip); got != `D:\Music\赤と青.flac` {
		t.Errorf("VIP song: %q, want its file", got)
	}
	if !a.playableHere(&vip) {
		t.Error("VIP song with its file is grey")
	}
	if got := a.localFileFor(free); got != "" {
		t.Errorf("playable song, not asked to prefer files: %q", got)
	}
	other := vip
	other.Name = "別の歌"
	if a.playableHere(&other) {
		t.Error("VIP song without a file plays")
	}
}
