// Package unlock lifts NetEase Cloud Music's region limits for a listener
// abroad, the way the NetEaseMusicWorld++ browser extension does: it opens
// music.163.com once in a browser, with X-Real-IP, an address in mainland
// China, on the requests to music.163.com alone. NetEase then takes the
// account for one in China for a few days, in this app, the official
// clients and the phone app alike.
//
// Calling the website's interfaces one by one with the header was tried and
// did not do it: what NetEase looks at is the page itself and the requests
// it makes as it loads. So a real browser opens it, Edge or Chrome, on a
// profile of the app's own, kept out of sight, and signed in with the
// app's own session: the listener never signs in on the website, and no
// website session runs out.
package unlock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultIP is the extension's address, which has worked for years.
const DefaultIP = "211.161.244.70"

var (
	// ErrNoBrowser is the error when neither Edge nor Chrome is found.
	ErrNoBrowser = errors.New("unlock: no Edge or Chrome")
	// ErrPageFailed is the website not opening: the network, or a proxy.
	ErrPageFailed = errors.New("unlock: music.163.com did not open")
	// ErrSignedOut is the website not taking the session it was given.
	ErrSignedOut = errors.New("unlock: the website did not take the session")
	// The rest tell apart what ErrPageFailed once said of all (fork).
	// ErrBrowserStart is the browser not starting, or not answering.
	ErrBrowserStart = errors.New("unlock: the browser did not start")
	// ErrBrowserGone is the browser closing, or its connection, midway.
	ErrBrowserGone = errors.New("unlock: the browser closed midway")
	// ErrPageSlow is the website answering, its page not done loading in
	// time.
	ErrPageSlow = errors.New("unlock: music.163.com answered, but did not finish loading")
	// ErrSiteDown is the website answering with an error, as 503.
	ErrSiteDown = errors.New("unlock: music.163.com answered with an error")
	// ErrUnverified is the page done, whom it took, or whether the
	// requests went with the address, untold: the refresh may not have
	// done anything.
	ErrUnverified = errors.New("unlock: the page opened, but the refresh could not be checked")
	// ErrWrongAccount is the website taking the session for another
	// account than the app's.
	ErrWrongAccount = errors.New("unlock: the website took another account")
)

// Options say how a refresh goes.
type Options struct {
	IP         string            // the address in China to give
	Cookies    map[string]string // the session: MUSIC_U, and __csrf
	ProfileDir string            // the browser profile of the app's own
	Browser    string            // the browser to use; found if empty

	Home      string   // the page to open; music.163.com if empty
	Pattern   string   // the requests that get the header
	ExtraArgs []string // more arguments for the browser, for tests
	Log       func(string)

	// AccountID is the app's account, which the website must take the
	// session for; 0 for any.
	AccountID int64

	Timeout time.Duration // the whole refresh; a minute if zero
	Idle    time.Duration // quiet this long, the page is done loading
	Settle  time.Duration // waiting for quiet, at most this long
	// LoadGrace is how long after its DOM is ready a page whose own
	// document answered, and whose requests to NetEase are done, may go on
	// waiting for its load, held up by others' (fork); 10 seconds if zero.
	LoadGrace time.Duration
}

// Result is what a refresh found.
type Result struct {
	Nickname string // whom the website took the session for
	Tagged   int    // the requests that went with the address
}

// ValidIP reports whether s is an IPv4 address.
func ValidIP(s string) bool {
	ip := net.ParseIP(strings.TrimSpace(s))
	return ip != nil && ip.To4() != nil && !strings.Contains(s, ":")
}

// RandomIP returns an address in a block of China Telecom's, as the API
// project NeteaseCloudMusicApi falls back to.
func RandomIP() string {
	return fmt.Sprintf("116.%d.%d.%d", 25+rand.IntN(70), 1+rand.IntN(254), 1+rand.IntN(254))
}

// FindBrowser returns the path of Edge or Chrome, or "".
func FindBrowser() string {
	var paths []string
	switch runtime.GOOS {
	case "windows":
		for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
			if root == "" {
				continue
			}
			paths = append(paths,
				filepath.Join(root, `Microsoft\Edge\Application\msedge.exe`),
				filepath.Join(root, `Google\Chrome\Application\chrome.exe`))
		}
	case "darwin":
		paths = []string{
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		}
	default:
		for _, name := range []string{"microsoft-edge", "google-chrome", "chromium", "chromium-browser"} {
			if p, err := exec.LookPath(name); err == nil {
				paths = append(paths, p)
			}
		}
	}
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

var running sync.Mutex

// Refresh opens the website once, as the extension would, and closes it.
func Refresh(ctx context.Context, o Options) (res *Result, err error) {
	if !running.TryLock() {
		return nil, errors.New("unlock: already refreshing")
	}
	defer running.Unlock()
	// Each refresh's lines in the log go under an ID of its own, short
	// lived, to tell one's from another's (fork).
	attempt := fmt.Sprintf("%04x", rand.IntN(1<<16))
	began := time.Now()
	defer func() {
		if err != nil && o.Log != nil {
			o.Log(fmt.Sprintf("[%s] failed after %.1fs: %v", attempt, time.Since(began).Seconds(), err))
		}
	}()

	if !ValidIP(o.IP) {
		return nil, fmt.Errorf("unlock: %q is not an IPv4 address", o.IP)
	}
	if o.Home == "" {
		o.Home = "https://music.163.com/"
	}
	if o.Pattern == "" {
		o.Pattern = "*://music.163.com/*"
	}
	if o.Timeout == 0 {
		o.Timeout = time.Minute
	}
	if o.Idle == 0 {
		o.Idle = 1200 * time.Millisecond
	}
	if o.Settle == 0 {
		o.Settle = 6 * time.Second
	}
	logf := func(format string, args ...any) {
		if o.Log != nil {
			o.Log("[" + attempt + "] " + fmt.Sprintf(format, args...))
		}
	}
	browser := o.Browser
	if browser == "" {
		browser = FindBrowser()
	}
	if browser == "" {
		return nil, ErrNoBrowser
	}
	home, err := url.Parse(o.Home)
	if err != nil {
		return nil, err
	}
	// The browser, out of sight, telling its DevTools port in the profile.
	if err := os.MkdirAll(o.ProfileDir, 0o700); err != nil {
		return nil, err
	}
	dropSpares(o.ProfileDir)
	// Starting it has a time of its own, each try (portWait), so that a
	// browser that hangs gets to the next try too; the page's time
	// (o.Timeout) starts once it runs (fork).
	b, err := launch(ctx, browser, o)
	if notStarted(err) {
		// A browser left running on the profile, by an app that quit
		// halfway: it goes, and the browser starts again.
		logf("%v: ending what held the profile", err)
		n := endStale(browser, o.ProfileDir)
		logf("ended %d process(es) on it", n)
		b, err = launch(ctx, browser, o)
	}
	if notStarted(err) {
		// Held still, by what could not be ended or found (the user's
		// recordings, build-16: three refreshes in a row failed so): a
		// profile of its own for this time, which nothing else can hold,
		// gone once it is done (fork).
		logf("%v: using a spare profile", err)
		spare, serr := os.MkdirTemp(filepath.Dir(o.ProfileDir), spareGlob)
		if serr == nil {
			defer os.RemoveAll(spare) // after the browser went: deferred first, run last
			so := o
			so.ProfileDir = spare
			b, err = launch(ctx, browser, so)
		}
	}
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	cmd, exited, port, path := b.cmd, b.exited, b.port, b.path
	defer b.release()
	defer func() {
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			<-exited
		}
	}()

	ws, err := dialWS("127.0.0.1:"+port, path, 10*time.Second)
	if err != nil {
		cmd.Process.Kill()
		return nil, fmt.Errorf("%w: DevTools: %w", ErrBrowserStart, err)
	}
	c := newCDP(ws)
	defer c.close()
	// However it ends, the browser goes: politely first.
	defer func() {
		closeCtx, done := context.WithTimeout(context.Background(), 3*time.Second)
		c.call(closeCtx, "", "Browser.close", nil, nil)
		done()
	}()

	// The browser's own time, apart from its closing after.
	defer func() { logf("browser done after %.1fs", time.Since(began).Seconds()) }()
	return visit(ctx, c, o, home, logf)
}

// errProfileInUse is a browser that closed as soon as it started: another,
// on the same profile, took what it was to open.
var errProfileInUse = fmt.Errorf("%w: it closed at once (is the profile open elsewhere?)", ErrBrowserStart)

// errStuck is a browser still running portWait on, its DevTools port
// untold: stuck on the profile, or on a window it shows out of sight
// (fork).
var errStuck = fmt.Errorf("%w: it did not tell its DevTools port", ErrBrowserStart)

// portWait is how long one try at starting the browser waits for its port.
const portWait = 15 * time.Second

// notStarted is a try at starting the browser that another may mend: on
// the profile freed, or on a spare one.
func notStarted(err error) bool {
	return errors.Is(err, errProfileInUse) || errors.Is(err, errStuck)
}

// launched is the browser started, and its DevTools.
type launched struct {
	cmd        *exec.Cmd
	exited     chan struct{}
	port, path string
	release    func() // ends what is left of it (bindToApp)
}

// launch starts the browser on o's profile, out of sight, bound to end with
// the app, and waits for the DevTools port it tells in the profile.
func launch(ctx context.Context, browser string, o Options) (*launched, error) {
	portFile := filepath.Join(o.ProfileDir, "DevToolsActivePort")
	os.Remove(portFile)
	args := []string{
		"--user-data-dir=" + o.ProfileDir,
		"--remote-debugging-port=0",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-sync",
		"--hide-crash-restore-bubble",
		"--disable-features=Translate",
		"--window-position=-32000,-32000",
		"--window-size=1000,700",
	}
	args = append(args, o.ExtraArgs...)
	args = append(args, "about:blank")
	cmd := exec.Command(browser, args...)
	hideWindow(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("unlock: starting the browser: %w", err)
	}
	r := &launched{cmd: cmd, exited: make(chan struct{}), release: bindToApp(cmd)}
	go func() {
		cmd.Wait()
		close(r.exited)
	}()
	started := time.Now()
	tryCtx, done := context.WithTimeout(ctx, portWait)
	port, path, err := waitPortFile(tryCtx, portFile, r.exited, relaunchWait)
	done()
	if err != nil {
		cmd.Process.Kill()
		<-r.exited
		r.release() // and what it handed over to, in the job too
		took := time.Since(started).Round(100 * time.Millisecond)
		switch {
		case errors.Is(err, errProfileInUse):
			err = fmt.Errorf("%w (exit code %d, after %v)", err, cmd.ProcessState.ExitCode(), took)
		case ctx.Err() == nil:
			err = fmt.Errorf("%w (in %v)", errStuck, took)
		}
		return nil, err
	}
	r.port, r.path = port, path
	return r, nil
}

// relaunchWait is how long, once the browser started closed again, its
// DevTools port is still waited for: Edge, updated meanwhile or handing
// over to a process of its own, can close the one started and go on in
// another, which tells the port in its place (fork).
const relaunchWait = 6 * time.Second

// spareGlob names the spare profiles, beside the profile (os.MkdirTemp).
const spareGlob = "unlock-spare-*"

// dropSpares removes the spare profiles that earlier refreshes could not,
// their browser holding files of them still as they ended.
func dropSpares(profile string) {
	old, _ := filepath.Glob(filepath.Join(filepath.Dir(profile), spareGlob))
	for _, d := range old {
		os.RemoveAll(d)
	}
}

// waitPortFile waits for the DevTools port the browser tells in file,
// still for grace once the process started (exited) closed.
func waitPortFile(ctx context.Context, file string, exited <-chan struct{}, grace time.Duration) (port, path string, err error) {
	var gone <-chan time.Time
	for {
		if b, err := os.ReadFile(file); err == nil {
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			if len(lines) >= 2 {
				if _, err := strconv.Atoi(strings.TrimSpace(lines[0])); err == nil {
					return strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), nil
				}
			}
		}
		select {
		case <-exited:
			exited = nil
			gone = time.After(grace)
		case <-gone:
			return "", "", errProfileInUse
		case <-ctx.Done():
			return "", "", fmt.Errorf("%w: %w", ErrBrowserStart, ctx.Err())
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// skipped are the kinds of request that have nothing to do with it, and
// take most of the page's time: they are not loaded at all.
var skipped = map[string]bool{"Image": true, "Media": true, "Font": true}

func visit(ctx context.Context, c *cdp, o Options, home *url.URL, logf func(string, ...any)) (*Result, error) {
	// The page the browser opened with.
	var targets struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := c.call(ctx, "", "Target.getTargets", nil, &targets); err != nil {
		return nil, err
	}
	target := ""
	for _, t := range targets.TargetInfos {
		if t.Type == "page" {
			target = t.TargetID
			break
		}
	}
	if target == "" {
		var made struct {
			TargetID string `json:"targetId"`
		}
		if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &made); err != nil {
			return nil, err
		}
		target = made.TargetID
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, &attached); err != nil {
		return nil, err
	}
	sid := attached.SessionID
	call := func(method string, params, out any) error { return c.call(ctx, sid, method, params, out) }

	// What the page did, as its events tell (fork, after the review of
	// build-21): which document is the page's own, how it answered, how far
	// it got, and what it still waits for, so that a refresh that cannot
	// finish ends at once, with why, and one that only timed out says how
	// far it got.
	var (
		mu         sync.Mutex
		tagged     int
		continuing int                   // requests paused, not yet sent on
		inflight   = map[string]string{} // request ID: its host
		lastSeen   = time.Now()
		navSent    bool // events from before the page was asked for are not its
		docs       = map[string]*pageDoc{}
		domAt      time.Duration // when, once dom
		loadAt     time.Duration // when, once load
		dom, load  bool
		failed     = make(chan error, 1)
		started    = time.Now()
	)
	fail := func(err error) {
		select {
		case failed <- err:
		default:
		}
	}
	doc := func(id string) *pageDoc {
		d := docs[id]
		if d == nil {
			d = &pageDoc{}
			docs[id] = d
		}
		return d
	}
	stop := c.on(func(method string, params json.RawMessage, session string) {
		if session != sid {
			return
		}
		switch method {
		case "Fetch.requestPaused":
			var p struct {
				RequestID    string `json:"requestId"`
				ResourceType string `json:"resourceType"`
				Request      struct {
					Headers map[string]string `json:"headers"`
				} `json:"request"`
			}
			if json.Unmarshal(params, &p) != nil {
				return
			}
			mu.Lock()
			continuing++
			mu.Unlock()
			// Answered from another goroutine: this one reads the replies.
			go func() {
				defer func() {
					mu.Lock()
					continuing--
					mu.Unlock()
				}()
				if skipped[p.ResourceType] {
					c.call(ctx, sid, "Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"}, nil)
					return
				}
				headers := []map[string]string{}
				for k, v := range p.Request.Headers {
					if !strings.EqualFold(k, "X-Real-IP") {
						headers = append(headers, map[string]string{"name": k, "value": v})
					}
				}
				headers = append(headers, map[string]string{"name": "X-Real-IP", "value": o.IP})
				err := c.call(ctx, sid, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID, "headers": headers}, nil)
				if err == nil {
					mu.Lock()
					tagged++ // only once it went, with the address
					mu.Unlock()
					return
				}
				if ctx.Err() != nil {
					return
				}
				// Not sent on, it would hang the page: sent on as it was.
				if c.call(ctx, sid, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID}, nil) == nil || ctx.Err() != nil {
					return
				}
				if p.ResourceType == "Document" {
					fail(fmt.Errorf("%w: the page's request could not go on: %v", ErrPageFailed, err))
				}
			}()
		case "Network.requestWillBeSent":
			var p struct {
				RequestID string `json:"requestId"`
				LoaderID  string `json:"loaderId"`
				FrameID   string `json:"frameId"`
				Type      string `json:"type"`
				Request   struct {
					URL string `json:"url"`
				} `json:"request"`
			}
			json.Unmarshal(params, &p)
			mu.Lock()
			host := hostOf(p.Request.URL)
			inflight[p.RequestID] = host
			if p.Type == "Document" {
				d := doc(p.RequestID)
				d.loader, d.frame = p.LoaderID, p.FrameID
			}
			if neteaseHost(host) {
				lastSeen = time.Now()
			}
			mu.Unlock()
		case "Network.responseReceived":
			var p struct {
				RequestID string `json:"requestId"`
				LoaderID  string `json:"loaderId"`
				FrameID   string `json:"frameId"`
				Type      string `json:"type"`
				Response  struct {
					Status int `json:"status"`
				} `json:"response"`
			}
			json.Unmarshal(params, &p)
			if p.Type != "Document" {
				return
			}
			mu.Lock()
			d := doc(p.RequestID)
			if p.LoaderID != "" {
				d.loader = p.LoaderID
			}
			if p.FrameID != "" {
				d.frame = p.FrameID
			}
			d.status = p.Response.Status
			mu.Unlock()
		case "Network.loadingFinished", "Network.loadingFailed":
			var p struct {
				RequestID string `json:"requestId"`
				Type      string `json:"type"`
				ErrorText string `json:"errorText"`
				Canceled  bool   `json:"canceled"`
			}
			json.Unmarshal(params, &p)
			mu.Lock()
			if neteaseHost(inflight[p.RequestID]) {
				lastSeen = time.Now()
			}
			delete(inflight, p.RequestID)
			if method == "Network.loadingFailed" && p.Type == "Document" && !p.Canceled {
				doc(p.RequestID).failed = orText(p.ErrorText, "failed")
			}
			mu.Unlock()
		case "Page.domContentEventFired":
			mu.Lock()
			if navSent && !dom {
				dom, domAt = true, time.Since(started)
			}
			mu.Unlock()
		case "Page.loadEventFired":
			mu.Lock()
			if navSent && !load {
				load, loadAt = true, time.Since(started)
			}
			mu.Unlock()
		}
	})
	defer stop()

	patterns := []map[string]any{{"urlPattern": o.Pattern, "requestStage": "Request"}}
	for kind := range skipped {
		patterns = append(patterns, map[string]any{"urlPattern": "*", "resourceType": kind, "requestStage": "Request"})
	}
	for _, step := range []struct {
		method string
		params any
	}{
		{"Fetch.enable", map[string]any{"patterns": patterns}},
		{"Page.enable", nil},
		{"Network.enable", nil},
	} {
		if err := call(step.method, step.params, nil); err != nil {
			return nil, err
		}
	}

	// The app's session, in place of whatever the profile had.
	domain := "." + home.Hostname()
	for name, value := range o.Cookies {
		if value == "" {
			continue
		}
		call("Network.deleteCookies", map[string]any{"name": name, "domain": domain}, nil)
		call("Network.deleteCookies", map[string]any{"name": name, "url": o.Home}, nil)
		var set struct {
			Success *bool `json:"success"`
		}
		err := call("Network.setCookie", map[string]any{
			"name": name, "value": value, "domain": domain, "path": "/",
			"secure": home.Scheme == "https", "httpOnly": name == "MUSIC_U",
			"expires": time.Now().Add(30 * 24 * time.Hour).Unix(),
		}, &set)
		if err != nil {
			return nil, err
		}
		if set.Success != nil && !*set.Success {
			return nil, fmt.Errorf("unlock: setting %s refused", name)
		}
	}

	logf("opening %s", o.Home)
	mu.Lock()
	navSent, started = true, time.Now()
	mu.Unlock()
	var nav struct {
		FrameID   string `json:"frameId"`
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	if err := call("Page.navigate", map[string]any{"url": o.Home}, &nav); err != nil {
		return nil, gone(c, fmt.Errorf("%w: %w", ErrPageFailed, err))
	}
	if nav.ErrorText != "" {
		return nil, fmt.Errorf("%w: %s", ErrPageFailed, nav.ErrorText)
	}
	// The page's own document: the one of the loader the navigation
	// started, or, a browser that tells none, of the frame it opened in.
	mainDoc := func() *pageDoc {
		var best *pageDoc
		for _, d := range docs {
			switch {
			case nav.LoaderID != "" && d.loader == nav.LoaderID:
				return d
			case nav.LoaderID == "" && (nav.FrameID == "" || d.frame == nav.FrameID):
				best = d
			}
		}
		return best
	}
	// How far it got, for a refresh that ran out of time.
	progress := func() string {
		mu.Lock()
		defer mu.Unlock()
		var parts []string
		if d := mainDoc(); d != nil && d.status > 0 {
			parts = append(parts, fmt.Sprintf("page answered HTTP %d", d.status))
		} else {
			parts = append(parts, "page not answered")
		}
		if dom {
			parts = append(parts, fmt.Sprintf("DOM ready at %.1fs", domAt.Seconds()))
		}
		hosts := map[string]int{}
		for _, h := range inflight {
			hosts[h]++
		}
		if len(hosts) > 0 {
			var waits []string
			for h, n := range hosts {
				waits = append(waits, fmt.Sprintf("%s×%d", h, n))
			}
			sort.Strings(waits)
			if len(waits) > 6 {
				waits = append(waits[:6], "…")
			}
			parts = append(parts, fmt.Sprintf("%d requests waiting (%s)", len(inflight), strings.Join(waits, ", ")))
		}
		parts = append(parts, fmt.Sprintf("%d with the address", tagged))
		return strings.Join(parts, ", ")
	}
	// Until it loaded: it ends sooner, for good, on the page's document
	// failing, on the browser gone, or on its request not going on. A page
	// whose own document answered, its DOM ready, and its requests to
	// NetEase done, goes on without its load, after LoadGrace: what holds
	// that up is others', as a counter's script, which have nothing to do
	// with it (fork, the user's choice: five refreshes of the user's had
	// run out of time so, it seems).
	grace := o.LoadGrace
	if grace <= 0 {
		grace = 10 * time.Second
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		mu.Lock()
		d, done := mainDoc(), load
		reason := ""
		if d != nil {
			reason = d.failed
		}
		ready := !done && dom && d != nil && d.status >= 200 && d.status < 400 &&
			time.Since(started) >= domAt+grace && ourInflight(inflight) == 0 && time.Since(lastSeen) >= o.Idle
		mu.Unlock()
		if reason != "" {
			return nil, fmt.Errorf("%w: %s", ErrPageFailed, reason)
		}
		if d != nil && d.status >= 400 {
			// The website said no: no load is waited for (fork, after the
			// review of build-24).
			return nil, fmt.Errorf("%w: HTTP %d", ErrSiteDown, d.status)
		}
		if ready {
			logf("its load held up by others' (%s): going on without it", progress())
			break
		}
		if done {
			break
		}
		select {
		case err := <-failed:
			return nil, err
		case <-c.done:
			return nil, gone(c, nil)
		case <-ctx.Done():
			mu.Lock()
			answered := mainDoc() != nil && mainDoc().status > 0
			mu.Unlock()
			if answered {
				return nil, fmt.Errorf("%w: %w (%s)", ErrPageSlow, ctx.Err(), progress())
			}
			return nil, fmt.Errorf("%w: %w (%s)", ErrPageFailed, ctx.Err(), progress())
		case <-tick.C:
		}
	}
	mu.Lock()
	status := 0
	if d := mainDoc(); d != nil {
		status = d.status
	}
	mu.Unlock()
	switch {
	case status >= 400:
		return nil, fmt.Errorf("%w: HTTP %d", ErrSiteDown, status)
	case status == 0:
		// Loaded, but no answer of this navigation's own document was
		// seen: what loaded may be another (fork, after the review of
		// build-24).
		return nil, fmt.Errorf("%w: the page's own document was not seen", ErrUnverified)
	}
	var href struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	if err := call("Runtime.evaluate", map[string]any{"expression": "location.href", "returnByValue": true}, &href); err != nil {
		return nil, gone(c, fmt.Errorf("%w: where the page is could not be read: %v", ErrUnverified, err))
	}
	if strings.HasPrefix(href.Result.Value, "chrome-error:") {
		return nil, fmt.Errorf("%w: the browser showed its error page", ErrPageFailed)
	}
	if at, err := url.Parse(href.Result.Value); err != nil || !strings.EqualFold(at.Hostname(), home.Hostname()) {
		return nil, fmt.Errorf("%w: the page is not the website's (%s)", ErrUnverified, hostOf(href.Result.Value))
	}

	// The page's own requests, the ones that matter, come after its load;
	// and those paused are let go before they are counted.
	until := time.Now().Add(o.Settle)
	for {
		mu.Lock()
		quiet := ourInflight(inflight) == 0 && time.Since(lastSeen) >= o.Idle
		paused := continuing
		mu.Unlock()
		if paused == 0 && (quiet || !time.Now().Before(until)) {
			break
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w (%s)", ErrPageSlow, ctx.Err(), progress())
		case <-c.done:
			return nil, gone(c, nil)
		case <-time.After(50 * time.Millisecond):
		}
	}

	// Whom the page took the session for: the website keeps it in GUser.
	var who struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
		ExceptionDetails json.RawMessage `json:"exceptionDetails"`
	}
	err := call("Runtime.evaluate", map[string]any{
		"expression":    `JSON.stringify(typeof GUser === "object" && GUser ? {id: GUser.userId || 0, name: GUser.nickname || ""} : null)`,
		"returnByValue": true,
	}, &who)
	if err == nil && len(who.ExceptionDetails) > 0 {
		err = errors.New("the page's script failed")
	}
	if err != nil {
		return nil, gone(c, fmt.Errorf("%w: %v", ErrUnverified, err))
	}
	var user *struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	json.Unmarshal([]byte(who.Result.Value), &user)
	mu.Lock()
	n := tagged
	mu.Unlock()
	took := fmt.Sprintf("page HTTP %d, DOM %.1fs, load %.1fs", status, domAt.Seconds(), loadAt.Seconds())
	if !load {
		took = fmt.Sprintf("page HTTP %d, DOM %.1fs, load not come", status, domAt.Seconds())
	}
	switch {
	case user == nil:
		return nil, fmt.Errorf("%w: the page did not say whom it took (%s)", ErrUnverified, took)
	case user.ID == 0 && len(o.Cookies) > 0:
		return nil, ErrSignedOut
	case o.AccountID != 0 && user.ID != o.AccountID:
		return nil, ErrWrongAccount
	case n == 0:
		return nil, fmt.Errorf("%w: no request went with the address (%s)", ErrUnverified, took)
	}
	logf("done: %d requests with %s; %s, the account checked", n, o.IP, took)
	return &Result{Nickname: user.Name, Tagged: n}, nil
}

// pageDoc is a document the page loaded: of which loader and frame, how it
// answered, and why it failed, if it did.
type pageDoc struct {
	loader, frame string
	status        int
	failed        string
}

// gone is err, or the browser gone, if that is why: what a command failed
// of, once the connection closed.
func gone(c *cdp, err error) error {
	select {
	case <-c.done:
		c.mu.Lock()
		why := c.closed
		c.mu.Unlock()
		return fmt.Errorf("%w: %v", ErrBrowserGone, why)
	default:
		return err
	}
}

// neteaseHost is whether host is NetEase's: the website's, or where it keeps
// its scripts and styles. The page's other requests, as counters', are not
// waited for to be done.
func neteaseHost(host string) bool {
	for _, d := range []string{"163.com", "126.net"} {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// ourInflight is how many of inflight are NetEase's.
func ourInflight(inflight map[string]string) int {
	n := 0
	for _, h := range inflight {
		if neteaseHost(h) {
			n++
		}
	}
	return n
}

// hostOf is the host of the address u, nothing of its path or query.
func hostOf(u string) string {
	if p, err := url.Parse(u); err == nil && p.Host != "" {
		return p.Host
	}
	return "?"
}

func orText(s, or string) string {
	if s == "" {
		return or
	}
	return s
}
