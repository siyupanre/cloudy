package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"netease-music-mygo/internal/netease"
)

// A song can be made louder or quieter on its own, as foobar2000's track
// gain does: a file that came quiet from where it was downloaded, say. It
// adds to 音量均衡, on or off, and lifts a song only as far as its peaks
// stay below full scale (player.levelGain). What was set is kept in the
// settings, by the song's id, wherever it plays from, or by the path of a
// file NetEase does not know.

// trackGainSteps are the gains its menu offers, in dB.
var trackGainSteps = []float64{12, 9, 6, 4, 2, 0, -2, -4, -6, -9}

// trackGainKey keys t's own gain, "" for what has none: an episode.
func trackGainKey(t netease.Track) string {
	switch {
	case t.ProgramID != 0:
		return ""
	case t.ID > 0:
		return strconv.FormatInt(t.ID, 10)
	case t.LocalPath != "":
		return "file:" + strings.ToLower(filepath.Clean(t.LocalPath))
	}
	return ""
}

// trackGainOf is t's own gain, in dB, 0 for none.
func (a *app) trackGainOf(t netease.Track) float64 {
	if k := trackGainKey(t); k != "" {
		return a.settings.TrackGain[k]
	}
	return 0
}

// setTrackGain sets t's own gain to db, the song playing at once if it is.
func (a *app) setTrackGain(t netease.Track, db float64) {
	k := trackGainKey(t)
	if k == "" {
		return
	}
	if db == 0 {
		delete(a.settings.TrackGain, k)
	} else {
		if a.settings.TrackGain == nil {
			a.settings.TrackGain = map[string]float64{}
		}
		a.settings.TrackGain[k] = db
	}
	a.changed()
	a.pl.SetVolume(a.volume)
	if db == 0 {
		a.toast = "已恢复原来的音量"
	} else {
		a.toast = "这首歌的音量已调整为 " + trackGainLabel(db)
	}
}

// ownGainPlaying reports whether the song playing has its own gain.
func (a *app) ownGainPlaying() bool {
	cur := a.pl.Current()
	return cur != nil && a.trackGainOf(*cur) != 0
}

// trackGainLabel says db as the menu does: +3 dB.
func trackGainLabel(db float64) string {
	return fmt.Sprintf("%+g dB", db)
}

// trackGainAction is 单曲音量 of the menu of t playing, under 音质, its gains
// in a menu of their own.
func (a *app) trackGainAction(t netease.Track) (menuAction, bool) {
	if trackGainKey(t) == "" {
		return menuAction{}, false
	}
	cur := a.trackGainOf(t)
	var steps []menuAction
	known := false
	for _, db := range trackGainSteps {
		label := trackGainLabel(db)
		switch {
		case db == 0:
			label = "原样"
		case db > 0:
			label += "（调大）"
		}
		known = known || db == cur
		steps = append(steps, menuAction{label: label, checked: db == cur, do: func() { a.setTrackGain(t, db) }})
	}
	if !known {
		// Set some other way, it shows where it is too.
		steps = append([]menuAction{{label: trackGainLabel(cur), checked: true, do: func() {}}}, steps...)
	}
	label := "单曲音量"
	if cur != 0 {
		label += "：" + trackGainLabel(cur)
	}
	return menuAction{label: label, icon: iconVolume, sub: [][]menuAction{steps}}, true
}

// trackGainRow, under 音量均衡, says how many songs have their own gain,
// and can put them all back.
func (a *app) trackGainRow(k *settingsKit) {
	n := len(a.settings.TrackGain)
	if n == 0 {
		return
	}
	desc := "在播放栏或播放页的“…”→“音质”→“单曲音量”里单独调整过的歌，下次播放也按调整后的音量"
	k.rowOf(settingRow{label: "单曲音量", desc: fmt.Sprintf("已单独调整 %d 首歌", n), keep: true, tip: desc}, func() {
		k.confirm("track-gain-clear", "全部恢复", false, func() {
			a.settings.TrackGain = nil
			a.changed()
			a.pl.SetVolume(a.volume)
			a.toast = "所有歌曲都已恢复原来的音量"
		})
	})
}
