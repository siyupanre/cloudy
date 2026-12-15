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

// Drive the production visitor with an in-memory browser. "other_loader"
// supplies a response for a different document after navigation is sent.
func TestB24Signals(t *testing.T) {
	for _, scenario := range []string{"control", "other_loader", "no_document", "unloaded_503", "late_load", "wrong_account", "bad_location"} {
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
					case "Network.setCookie":
						out["success"] = true
					case "Page.navigate":
						out["frameId"] = "frame"
						out["loaderId"] = "new"
					case "Runtime.evaluate":
						var args struct{ Expression string }
						json.Unmarshal(req.Params, &args)
						v := `{"id":7,"name":"test"}`
						if args.Expression == "location.href" {
							v = "https://example.test/"
							if scenario == "bad_location" {
								delete(reply, "result")
								reply["error"] = map[string]string{"message": "cannot inspect page location"}
							}
						}
						out["result"] = map[string]string{"value": v}
					}
					write(reply)
					if req.Method == "Runtime.evaluate" && scenario == "late_load" {
						var a struct{ Expression string }
						json.Unmarshal(req.Params, &a)
						if a.Expression != "location.href" {
							notify("Page.loadEventFired", map[string]any{"timestamp": 4})
						}
					}
					if req.Method == "Page.navigate" {
						notify("Fetch.requestPaused", map[string]any{"requestId": "r", "resourceType": "Document", "request": map[string]any{"url": "https://example.test/"}})
					}
					if req.Method == "Fetch.continueRequest" {
						code := 200
						if scenario == "unloaded_503" {
							code = 503
						}
						loader := "new"
						if scenario == "other_loader" {
							loader = "old"
						}
						if scenario != "no_document" {
							notify("Network.responseReceived", map[string]any{"requestId": "n", "frameId": "frame", "loaderId": loader, "type": "Document", "response": map[string]any{"status": code, "url": "https://example.test/"}})
						}
						if scenario == "late_load" {
							notify("Page.domContentEventFired", map[string]any{"timestamp": 2})
						} else if scenario != "unloaded_503" {
							notify("Page.loadEventFired", map[string]any{"timestamp": 3})
						}
					}
				}
			}()
			home, _ := url.Parse("https://example.test/")
			id := int64(7)
			if scenario == "wrong_account" {
				id = 9
			}
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			res, err := visit(ctx, c, Options{AccountID: id, LoadGrace: 10 * time.Millisecond, Home: home.String(), Cookies: map[string]string{"test": "dummy"}, Settle: time.Millisecond}, home, func(string, ...any) {})
			t.Logf("result=%+v error=%v deadline match=%v", res, err, errors.Is(err, context.DeadlineExceeded))
			switch scenario {
			case "control", "late_load":
				if err != nil {
					t.Error("normal visit failed", err)
				}
			case "wrong_account":
				if !errors.Is(err, ErrWrongAccount) {
					t.Error("account mismatch lost")
				}
			case "unloaded_503":
				if !errors.Is(err, ErrSiteDown) || !strings.Contains(err.Error(), "503") {
					t.Error("503 hidden by a missing load event")
				}
			default:
				if err == nil {
					t.Error("unverified navigation accepted")
				}
			}
		})
	}
}
