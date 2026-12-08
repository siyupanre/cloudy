package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/unlock"
)

// unlockState is the refresh of the overseas unlock (internal/unlock):
// whether one is under way, and how the last one ended.
type unlockState struct {
	running bool
	err     string // the last refresh's failure, for the listener; "" if it went well
}

// refreshUnlock is a refresh that tests swap: it needs a browser.
var refreshUnlock = unlock.Refresh

// unlockEvery is how often opening Cloudy refreshes by itself: NetEase
// keeps an account for one in China for about three days.
const unlockEvery = 12 * time.Hour

func (a *app) unlockIP() string {
	if ip := strings.TrimSpace(a.settings.UnlockIP); unlock.ValidIP(ip) {
		return ip
	}
	return unlock.DefaultIP
}

// unlockAtLaunch refreshes in the background soon after the app opens,
// signed in, unless the listener turned it off or it was done lately.
func (a *app) unlockAtLaunch() {
	if a.settings.UnlockNoAuto || a.profile == nil {
		return
	}
	if last := time.Unix(a.settings.UnlockLast, 0); time.Since(last) < unlockEvery {
		return
	}
	// Let the app open, and its first page load, before the browser.
	time.AfterFunc(8*time.Second, func() {
		a.post(func() { a.startUnlock(true) })
	})
}

// startUnlock opens music.163.com once in a browser out of sight, signed in
// as the app is, with a mainland address: see internal/unlock. auto is the
// app's own refresh, which says nothing when it goes well.
func (a *app) startUnlock(auto bool) {
	if a.unlock.running {
		return
	}
	if a.profile == nil {
		a.unlock.err = "先登录网易云账号"
		return
	}
	cookies := netease.SessionCookies()
	if cookies["MUSIC_U"] == "" {
		a.unlock.err = "读不到登录信息，重新登录一次再试"
		return
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		a.unlock.err = "找不到存放数据的文件夹"
		return
	}
	a.unlock.running, a.unlock.err = true, ""
	gen := a.accountGen
	ip := a.unlockIP()
	a.redraw()
	go func() {
		res, err := refreshUnlock(context.Background(), unlock.Options{
			IP:         ip,
			Cookies:    cookies,
			ProfileDir: filepath.Join(dir, "unlock-browser"),
			Log:        func(s string) { netease.DiagNote("UNLOCK %s", s) },
		})
		if err != nil {
			netease.DiagNote("UNLOCK failed: %v", err)
		}
		a.post(func() {
			a.unlock.running = false
			if gen != a.accountGen {
				return // another account since: its own refresh is to come
			}
			if err != nil {
				a.unlock.err = unlockFailure(err)
				a.say("unlock", "海外解锁刷新失败："+a.unlock.err)
				return
			}
			a.settings.UnlockLast = time.Now().Unix()
			a.changed()
			if !auto {
				who := ""
				if res != nil && res.Nickname != "" {
					who = "：" + res.Nickname
				}
				a.say("unlock", "已用国内 IP 刷新"+who)
			}
		})
	}()
}

// unlockFailure is err in words for the listener.
func unlockFailure(err error) string {
	switch {
	case errors.Is(err, unlock.ErrNoBrowser):
		return "没找到 Edge 或 Chrome"
	case errors.Is(err, unlock.ErrPageFailed):
		return "网易云网页打不开，检查网络或代理"
	case errors.Is(err, unlock.ErrSignedOut):
		return "网页版不认当前的登录，重新登录一次再试"
	case errors.Is(err, context.DeadlineExceeded):
		return "等太久了，网络可能不太好"
	case strings.Contains(err.Error(), "closed at once"), strings.Contains(err.Error(), "did not tell its DevTools port"):
		return "后台浏览器被占用，关掉多余的 Edge 窗口后再试"
	}
	return err.Error()
}

// setUnlockIP keeps ip, which an empty one puts back to the default.
func (a *app) setUnlockIP(ip string) {
	if ip == unlock.DefaultIP {
		ip = ""
	}
	a.settings.UnlockIP = ip
	a.changed()
}

// pasteUnlockIP takes the address on the clipboard.
func (a *app) pasteUnlockIP() {
	b, err := mygo.Clipboard.ReadFormat(transfer.Text)
	ip := strings.TrimSpace(string(b))
	if err != nil || !unlock.ValidIP(ip) {
		a.say("unlock-ip", "剪贴板里不是一个 IPv4 地址")
		return
	}
	a.setUnlockIP(ip)
	a.say("unlock-ip", "国内 IP 已改为 "+ip)
}

// unlockSettings are the overseas unlock's rows, under the account.
func (a *app) unlockSettings(k *settingsKit) {
	s := &a.settings
	k.group("海外解锁", func() {
		// How the last refresh went is the row's value; a failure, its
		// caution.
		r := settingRow{label: "刷新解锁", keep: true,
			tip: "用 Edge 或 Chrome 在后台打开一次网易云网页版，只给 music.163.com 的请求带上国内 IP，和 NetEaseMusicWorld++ 扩展的做法相同。网易会把账号当作在国内几天，电脑端、手机端都能用"}
		switch {
		case a.unlock.running:
			r.desc = "刷新中…"
		case a.unlock.err != "":
			r.desc, r.warn, r.keep = a.unlock.err, true, false
		case s.UnlockLast > 0:
			r.desc = "上次：" + commentTime(time.Unix(s.UnlockLast, 0), time.Now())
		default:
			r.desc = "还没有刷新过"
		}
		k.rowOf(r, func() {
			if k.button("unlock-refresh", "立即刷新", nil, a.unlock.running || a.profile == nil, false).Clicked() {
				a.startUnlock(false)
			}
		})
		k.row("国内 IP", "给网易云的请求带上的中国大陆地址，默认是扩展用的 "+unlock.DefaultIP+"。哪天刷新后还是受限，可能是这个地址失效了，换一个再刷新", func() {
			k.menu("unlock-ip", "国内 IP", a.unlockIP(), []string{"恢复默认", "随机换一个", "从剪贴板粘贴"}, func(i int) {
				switch i {
				case 0:
					a.setUnlockIP("")
				case 1:
					a.setUnlockIP(unlock.RandomIP())
				case 2:
					a.pasteUnlockIP()
				}
			})
		})
		k.row("打开时自动刷新", "打开 Cloudy 时，离上次刷新超过 12 小时就在后台刷新一次", func() {
			on := !s.UnlockNoAuto
			if settingSwitch(k.c.Key("unlock-auto"), &on).Label("打开时自动刷新").Changed() {
				s.UnlockNoAuto = !on
				a.changed()
			}
		})
	})
}
