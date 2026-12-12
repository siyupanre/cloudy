package unlock

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Simulate a single local browser session without credentials or network access.
// A timeout shortened for the test should retain its cause. A terminal browser
// error should surface directly. Old events or an error page cannot confirm success.
func TestLogReviewBrowserSignals(t *testing.T) {
	for _, scenario := range []string{"control", "navigation_error", "missing_load", "dom_only", "disconnect", "request_error", "previous_load", "http_503", "evaluation_error"} {
		t.Run(scenario, func(t *testing.T) {
			client, peer := net.Pipe()
			c := newCDP(&wsConn{conn: client, r: bufio.NewReader(client)})
			s := &wsConn{conn: peer, r: bufio.NewReader(peer)}
			defer c.close()
			defer peer.Close()
			go func() {
				write := func(v any) { b, _ := json.Marshal(v); _ = s.writeText(b) }
				notify := func(m string, p map[string]any) { write(map[string]any{"sessionId": "s", "method": m, "params": p}) }
				for {
					b, err := s.readMessage()
					if err != nil {
						return
					}
					var req cdpMessage
					if json.Unmarshal(b, &req) != nil {
						return
					}
					out := map[string]any{}
					reply := map[string]any{"id": req.ID, "result": out}
					switch req.Method {
					case "Target.getTargets":
						out["targetInfos"] = []any{map[string]string{"type": "page", "targetId": "tab"}}
					case "Target.attachToTarget":
						out["sessionId"] = "s"
					case "Page.enable":
						if scenario == "previous_load" {
							notify("Page.loadEventFired", map[string]any{"timestamp": 1})
						}
					case "Network.setCookie":
						out["success"] = true
					case "Page.navigate":
						out["frameId"] = "frame"
						out["loaderId"] = "new"
						if scenario == "navigation_error" {
							out["errorText"] = "net::ERR_NAME_NOT_RESOLVED"
						}
					case "Fetch.continueRequest":
						if scenario == "request_error" {
							delete(reply, "result")
							reply["error"] = map[string]string{"message": "simulated continuation failure"}
						}
					case "Runtime.evaluate":
						var args struct{ Expression string }
						json.Unmarshal(req.Params, &args)
						v := `{"id":7,"name":"test"}`
						if args.Expression == "location.href" {
							v = "https://example.test/"
						} else if scenario == "evaluation_error" {
							delete(reply, "result")
							reply["error"] = map[string]string{"message": "simulated evaluation failure"}
						}
						out["result"] = map[string]string{"value": v}
					}
					write(reply)
					if req.Method == "Page.navigate" {
						if scenario == "navigation_error" {
							continue
						}
						if scenario == "disconnect" {
							peer.Close()
							return
						}
						notify("Fetch.requestPaused", map[string]any{"requestId": "r", "resourceType": "Document", "request": map[string]any{"url": "https://example.test/"}})
					}
					if req.Method == "Fetch.continueRequest" && scenario != "request_error" {
						code := 200
						if scenario == "http_503" {
							code = 503
						}
						notify("Network.responseReceived", map[string]any{"requestId": "n", "frameId": "frame", "loaderId": "new", "type": "Document", "response": map[string]any{"status": code, "url": "https://example.test/"}})
						if scenario == "dom_only" {
							notify("Page.domContentEventFired", map[string]any{"timestamp": 2})
						}
						if scenario == "control" || scenario == "http_503" || scenario == "evaluation_error" {
							notify("Page.loadEventFired", map[string]any{"timestamp": 3})
						}
					}
				}
			}()
			home, _ := url.Parse("https://example.test/")
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			res, err := visit(ctx, c, Options{Home: home.String(), Cookies: map[string]string{"test": "dummy"}, Settle: time.Millisecond}, home, func(string, ...any) {})
			t.Logf("result=%+v error=%v deadline match=%v", res, err, errors.Is(err, context.DeadlineExceeded))
			switch scenario {
			case "control":
				if err != nil || res == nil || res.Nickname != "test" {
					t.Error("control did not complete")
				}
			case "navigation_error":
				if err == nil || !strings.Contains(err.Error(), "ERR_NAME_NOT_RESOLVED") {
					t.Error("navigation reason lost")
				}
			case "missing_load", "dom_only":
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Error("deadline not preserved as a typed cause")
				}
			case "disconnect", "request_error":
				if err == nil || strings.Contains(err.Error(), "deadline exceeded") {
					t.Error("terminal browser error masked by timeout")
				}
			default:
				if err == nil {
					t.Error("unverified page incorrectly reported as success")
				}
			}
		})
	}
}
