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

	Timeout time.Duration // the whole refresh; a minute if zero
	Idle    time.Duration // quiet this long, the page is done loading
	Settle  time.Duration // waiting for quiet, at most this long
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
func Refresh(ctx context.Context, o Options) (*Result, error) {
	if !running.TryLock() {
		return nil, errors.New("unlock: already refreshing")
	}
	defer running.Unlock()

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
			o.Log(fmt.Sprintf(format, args...))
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
		return nil, fmt.Errorf("unlock: DevTools: %w", err)
	}
	c := newCDP(ws)
	defer c.close()
	// However it ends, the browser goes: politely first.
	defer func() {
		closeCtx, done := context.WithTimeout(context.Background(), 3*time.Second)
		c.call(closeCtx, "", "Browser.close", nil, nil)
		done()
	}()

	res, err := visit(ctx, c, o, home, logf)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// errProfileInUse is a browser that closed as soon as it started: another,
// on the same profile, took what it was to open.
var errProfileInUse = errors.New("unlock: the browser closed at once (is the profile open elsewhere?)")

// errStuck is a browser still running portWait on, its DevTools port
// untold: stuck on the profile, or on a window it shows out of sight
// (fork).
var errStuck = errors.New("unlock: the browser did not tell its DevTools port")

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
			return "", "", fmt.Errorf("unlock: the browser did not start: %w", ctx.Err())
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

	var (
		mu       sync.Mutex
		tagged   int
		inflight = map[string]bool{}
		lastSeen = time.Now()
		loaded   = make(chan struct{}, 8)
	)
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
			// Answered from another goroutine: this one reads the replies.
			go func() {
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
				mu.Lock()
				tagged++
				mu.Unlock()
				c.call(ctx, sid, "Fetch.continueRequest", map[string]any{"requestId": p.RequestID, "headers": headers}, nil)
			}()
		case "Network.requestWillBeSent", "Network.loadingFinished", "Network.loadingFailed":
			var p struct {
				RequestID string `json:"requestId"`
			}
			json.Unmarshal(params, &p)
			mu.Lock()
			if method == "Network.requestWillBeSent" {
				inflight[p.RequestID] = true
			} else {
				delete(inflight, p.RequestID)
			}
			lastSeen = time.Now()
			mu.Unlock()
		case "Page.loadEventFired":
			select {
			case loaded <- struct{}{}:
			default:
			}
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
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := call("Page.navigate", map[string]any{"url": o.Home}, &nav); err != nil {
		return nil, err
	}
	if nav.ErrorText != "" {
		return nil, fmt.Errorf("%w: %s", ErrPageFailed, nav.ErrorText)
	}
	select {
	case <-loaded:
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %v", ErrPageFailed, ctx.Err())
	}
	var href struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	call("Runtime.evaluate", map[string]any{"expression": "location.href", "returnByValue": true}, &href)
	if strings.HasPrefix(href.Result.Value, "chrome-error:") {
		return nil, ErrPageFailed
	}

	// The page's own requests, the ones that matter, come after its load.
	until := time.Now().Add(o.Settle)
	for time.Now().Before(until) {
		mu.Lock()
		quiet := len(inflight) == 0 && time.Since(lastSeen) >= o.Idle
		mu.Unlock()
		if quiet {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}

	// Whom the page took the session for: the website keeps it in GUser.
	var who struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
	}
	call("Runtime.evaluate", map[string]any{
		"expression":    `JSON.stringify(typeof GUser === "object" && GUser ? {id: GUser.userId || 0, name: GUser.nickname || ""} : null)`,
		"returnByValue": true,
	}, &who)
	var user *struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	json.Unmarshal([]byte(who.Result.Value), &user)
	mu.Lock()
	n := tagged
	mu.Unlock()
	if user != nil && user.ID == 0 && len(o.Cookies) > 0 {
		return nil, ErrSignedOut
	}
	res := &Result{Tagged: n}
	if user != nil {
		res.Nickname = user.Name
	}
	logf("done: %d requests with %s", n, o.IP)
	return res, nil
}
