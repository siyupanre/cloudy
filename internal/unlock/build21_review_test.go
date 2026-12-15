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

// Emulate a loaded page and different account responses with a local in-memory connection.
func TestReviewRefreshEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, who string
		tag       bool
	}{
		{"unknown", "null", true}, {"no_requests", `{"id":9,"name":"test"}`, false}, {"signed_out", `{"id":0}`, true}, {"control", `{"id":9,"name":"test"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer server.Close()
			c := newCDP(&wsConn{conn: client, r: bufio.NewReader(client)})
			defer c.close()
			s := &wsConn{conn: server, r: bufio.NewReader(server)}
			go func() {
				send := func(m any) { b, _ := json.Marshal(m); s.writeText(b) }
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
					case "Runtime.evaluate":
						var p struct{ Expression string }
						json.Unmarshal(req.Params, &p)
						v := tc.who
						if p.Expression == "location.href" {
							v = "https://example.test/"
						}
						out["result"] = map[string]string{"value": v}
					}
					send(map[string]any{"id": req.ID, "result": out})
					if req.Method == "Page.navigate" {
						if tc.tag {
							send(map[string]any{"sessionId": "s", "method": "Fetch.requestPaused", "params": map[string]any{"requestId": "test", "resourceType": "Document", "request": map[string]any{}}})
						}
						if !tc.tag {
							send(map[string]any{"sessionId": "s", "method": "Network.responseReceived", "params": map[string]any{"requestId": "n", "type": "Document", "response": map[string]any{"status": 200}}})
							send(map[string]any{"sessionId": "s", "method": "Page.loadEventFired"})
						}
					}
					if req.Method == "Fetch.continueRequest" {
						// The page's own document answers (fork: a refresh
						// that saw none of it is not taken).
						send(map[string]any{"sessionId": "s", "method": "Network.responseReceived", "params": map[string]any{"requestId": "n", "type": "Document", "response": map[string]any{"status": 200}}})
						send(map[string]any{"sessionId": "s", "method": "Page.loadEventFired"})
					}
				}
			}()
			home, _ := url.Parse("https://example.test/")
			ctx, done := context.WithTimeout(context.Background(), 2*time.Second)
			defer done()
			res, err := visit(ctx, c, Options{Home: home.String(), Cookies: map[string]string{"test": "dummy"}, Settle: time.Millisecond}, home, func(string, ...any) {})
			switch tc.name {
			case "signed_out":
				if !errors.Is(err, ErrSignedOut) {
					t.Errorf("expected signed-out error, got %v", err)
				}
			case "control":
				if err != nil || res.Tagged != 1 || res.Nickname != "test" {
					t.Errorf("control: %+v %v", res, err)
				}
			default:
				if err == nil {
					t.Errorf("unverified refresh returned success: %+v", res)
				}
			}
		})
	}
}
