package unlock

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"testing"
	"time"
)

// A page whose own document answered, its DOM ready, goes on without its
// load once its requests to NetEase are done: what holds the load up is
// another site's. One still waiting for NetEase's runs out of time (fork).
func TestPageGoesOnWithoutOthersLoad(t *testing.T) {
	for _, tc := range []struct {
		name, host string
		ok         bool
	}{
		{"others", "hm.example-counter.com", true},
		{"neteases", "s3.music.126.net", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
					switch req.Method {
					case "Target.getTargets":
						out["targetInfos"] = []any{map[string]string{"type": "page", "targetId": "tab"}}
					case "Target.attachToTarget":
						out["sessionId"] = "s"
					case "Network.setCookie":
						out["success"] = true
					case "Page.navigate":
						out["frameId"], out["loaderId"] = "frame", "new"
					case "Runtime.evaluate":
						var args struct{ Expression string }
						json.Unmarshal(req.Params, &args)
						v := `{"id":7,"name":"test"}`
						if args.Expression == "location.href" {
							v = "https://example.test/"
						}
						out["result"] = map[string]string{"value": v}
					}
					write(map[string]any{"id": req.ID, "result": out})
					if req.Method == "Page.navigate" {
						notify("Fetch.requestPaused", map[string]any{"requestId": "r", "resourceType": "Document", "request": map[string]any{}})
					}
					if req.Method == "Fetch.continueRequest" {
						notify("Network.responseReceived", map[string]any{"requestId": "n", "frameId": "frame", "loaderId": "new", "type": "Document", "response": map[string]any{"status": 200}})
						notify("Page.domContentEventFired", map[string]any{"timestamp": 2})
						// A request that never ends, holding up the load.
						notify("Network.requestWillBeSent", map[string]any{"requestId": "slow", "type": "Script", "request": map[string]any{"url": "https://" + tc.host + "/x.js?a=1"}})
					}
				}
			}()
			home, _ := url.Parse("https://example.test/")
			ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
			defer cancel()
			res, err := visit(ctx, c, Options{Home: home.String(), Cookies: map[string]string{"test": "dummy"}, Settle: time.Millisecond, LoadGrace: 100 * time.Millisecond, AccountID: 7}, home, func(string, ...any) {})
			if tc.ok && (err != nil || res == nil || res.Tagged != 1) {
				t.Errorf("held up by another site's request: %+v %v", res, err)
			}
			if !tc.ok && !errors.Is(err, ErrPageSlow) {
				t.Errorf("with NetEase's request waiting: %+v %v", res, err)
			}
		})
	}
}
