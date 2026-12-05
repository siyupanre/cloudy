package netease

import (
	"cmp"
	"encoding/json"
)

// SessionCookies returns the session's cookies, MUSIC_U and __csrf, as the
// site holds them: for opening the website signed in as the app is
// (internal/unlock). Empty when nobody is signed in.
func SessionCookies() map[string]string {
	out := map[string]string{}
	for _, c := range httpClient.Jar.Cookies(siteURL) {
		if (c.Name == "MUSIC_U" || c.Name == "__csrf") && c.Value != "" {
			out[c.Name] = c.Value
		}
	}
	return out
}

// RawCall calls path ("/api/...") through the weapi, as the website does,
// and returns the reply as it came, for exporting the listener's own data
// whole (internal/export). A reply whose code is not 200 is a
// *RefusedError.
func RawCall(path string, data map[string]any) (json.RawMessage, error) {
	if data == nil {
		data = map[string]any{}
	}
	var raw json.RawMessage
	if err := weapiPost(path, data, &raw); err != nil {
		return nil, err
	}
	var st struct {
		Code    int    `json:"code"`
		Msg     string `json:"msg"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &st); err == nil && st.Code != 0 && st.Code != 200 {
		return nil, &RefusedError{Op: path, Code: st.Code, Msg: cmp.Or(st.Msg, st.Message)}
	}
	return raw, nil
}
