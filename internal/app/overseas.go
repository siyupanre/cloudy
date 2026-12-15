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
	// retried is the app's own refresh tried again this launch, after one
	// that failed for a while only (fork): once at most.
	retried bool
	// gen counts the refreshes asked for, for one put off to be dropped
	// once another came, or the account changed.
	gen int
}

// refreshUnlock is a refresh that tests swap: it needs a browser.
var refreshUnlock = unlock.Refresh

// unlockEvery is how often opening Cloudy refreshes by itself: NetEase
// keeps an account for one in China for about three days.
const unlockEvery = 12 * time.Hour

// unlockRetryAfter is how long the app's own refresh, failed for what may
// pass (the website slow, the browser gone), waits to try once more.
const unlockRetryAfter = 3 * time.Minute

func (a *app) unlockIP() string {
	if ip := strings.TrimSpace(a.settings.UnlockIP); unlock.ValidIP(ip) {
		return ip
	}
	return unlock.DefaultIP
}

// unlockedLately is whether a refresh worked for the account signed in, in
// the last unlockEvery: one for another account does not count (fork).
func (a *app) unlockedLately() bool {
	s := &a.settings
	if a.profile == nil || s.UnlockLast == 0 || s.UnlockAccount != 0 && s.UnlockAccount != a.profile.UserID {
		return false
	}
	return time.Since(time.Unix(s.UnlockLast, 0)) < unlockEvery
}

// unlockCooldown is how long after a refresh that did not work opening the
// app does not try by itself (fork, the user's choice): for one that keeps
// failing not to open a browser each time the app opens. Asked for, it
// goes at once.
const unlockCooldown = 30 * time.Minute

// unlockFailedLately is whether the last refresh tried did not work, and
// was tried less than unlockCooldown ago.
func (a *app) unlockFailedLately() bool {
	s := &a.settings
	if a.profile != nil && s.UnlockTriedBy != 0 && s.UnlockTriedBy != a.profile.UserID {
		return false // another account's
	}
	return s.UnlockTried > s.UnlockLast && time.Since(time.Unix(s.UnlockTried, 0)) < unlockCooldown
}

// unlockAtLaunch refreshes in the background soon after the app opens,
// signed in, unless the listener turned it off, it was done lately, or it
// failed a moment ago.
func (a *app) unlockAtLaunch() {
	if a.settings.UnlockNoAuto || a.profile == nil || a.unlockedLately() || a.unlockFailedLately() {
		return
	}
	a.unlockLater(8 * time.Second) // the app open, and its first page loaded, before the browser
}

// unlockLater has the app's own refresh run after d, if then it still is
// to: on, signed in as now, not done since (fork: what was asked before
// another account, or the switch turned off, is dropped).
func (a *app) unlockLater(d time.Duration) {
	a.unlock.gen++
	gen, account := a.unlock.gen, a.accountGen
	time.AfterFunc(d, func() {
		a.post(func() {
			if gen != a.unlock.gen || account != a.accountGen || a.settings.UnlockNoAuto || a.profile == nil || a.unlockedLately() {
				return
			}
			a.startUnlock(true)
		})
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
	a.unlock.gen++ // one put off goes: this is it
	gen := a.accountGen
	account := a.profile.UserID
	ip := a.unlockIP()
	how := "manual"
	if auto {
		how = "auto"
	}
	netease.DiagNote("UNLOCK %s refresh, %s", how, forkBuildNote())
	a.redraw()
	go func() {
		// The refresh logs how it went itself, failures too.
		_, err := refreshUnlock(context.Background(), unlock.Options{
			IP:         ip,
			Cookies:    cookies,
			AccountID:  account,
			ProfileDir: filepath.Join(dir, "unlock-browser"),
			Log:        func(s string) { netease.DiagNote("UNLOCK %s", s) },
		})
		a.post(func() {
			a.unlock.running = false
			if gen != a.accountGen {
				return // another account since: its own refresh is to come
			}
			s := &a.settings
			s.UnlockTried, s.UnlockTriedBy = time.Now().Unix(), account
			if err != nil {
				// What worked before is kept as it was: a failed or
				// unchecked refresh says nothing of it (fork).
				a.unlock.err = unlockFailure(err)
				a.changed()
				if auto && !a.unlock.retried && unlockPasses(err) {
					a.unlock.retried = true
					a.unlockLater(unlockRetryAfter)
					a.say("unlock", "海外解锁刷新失败："+a.unlock.err+"。3 分钟后自动再试一次")
					return
				}
				a.say("unlock", "海外解锁刷新失败："+a.unlock.err)
				return
			}
			s.UnlockLast, s.UnlockAccount = time.Now().Unix(), account
			a.changed()
			if !auto {
				a.say("unlock", "已刷新")
			}
		})
	}()
}

// unlockPasses is whether err may be gone by a later try: the website or
// the browser for a while, not the session, nor the account.
func unlockPasses(err error) bool {
	switch {
	case errors.Is(err, unlock.ErrSignedOut), errors.Is(err, unlock.ErrWrongAccount),
		errors.Is(err, unlock.ErrUnverified), errors.Is(err, unlock.ErrNoBrowser):
		return false
	}
	return errors.Is(err, unlock.ErrPageSlow) || errors.Is(err, unlock.ErrPageFailed) ||
		errors.Is(err, unlock.ErrSiteDown) || errors.Is(err, unlock.ErrBrowserGone) ||
		errors.Is(err, unlock.ErrBrowserStart) || errors.Is(err, context.DeadlineExceeded)
}

// unlockFailure is err in words for the listener: as it ended, each way
// its own (fork, after the review of build-21: they all said the network).
func unlockFailure(err error) string {
	var site string
	switch {
	case errors.Is(err, unlock.ErrNoBrowser):
		return "没找到 Edge 或 Chrome"
	case errors.Is(err, unlock.ErrBrowserStart):
		return "后台浏览器启动失败，可能被别的 Edge 窗口占用，稍后再试"
	case errors.Is(err, unlock.ErrBrowserGone):
		return "后台浏览器中途关闭了，再试一次"
	case errors.Is(err, unlock.ErrSignedOut):
		return "网页版不认当前的登录，重新登录一次再试"
	case errors.Is(err, unlock.ErrWrongAccount):
		return "网页版登录的不是当前账号，重新登录一次再试"
	case errors.Is(err, unlock.ErrUnverified):
		return "网页打开了，但没能确认刷新生效，可以再试一次"
	case errors.Is(err, unlock.ErrSiteDown):
		if i := strings.Index(err.Error(), "HTTP "); i >= 0 {
			site = "（" + err.Error()[i:] + "）"
		}
		return "网易云网站暂时不可用" + site + "，稍后再试"
	case errors.Is(err, unlock.ErrPageSlow):
		return "网页有回应，但一分钟内没加载完，稍后再试"
	case errors.Is(err, unlock.ErrPageFailed) && errors.Is(err, context.DeadlineExceeded):
		return "网易云网页一分钟内没有回应，检查网络或代理"
	case errors.Is(err, unlock.ErrPageFailed):
		if r := netReason(err.Error()); r != "" {
			return "网易云网页打不开（" + r + "），检查网络或代理"
		}
		return "网易云网页打不开，检查网络或代理"
	case errors.Is(err, context.DeadlineExceeded):
		return "等太久了，网络可能不太好"
	}
	return err.Error()
}

// netReason is the browser's name of a network error in s, as
// ERR_NAME_NOT_RESOLVED; "" for none.
func netReason(s string) string {
	i := strings.Index(s, "ERR_")
	if i < 0 {
		return ""
	}
	j := i
	for j < len(s) && (s[j] == '_' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
		j++
	}
	return s[i:j]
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
			r.desc = "上次刷新：" + commentTime(time.Unix(s.UnlockLast, 0), time.Now())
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
