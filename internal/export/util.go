package export

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Caller calls a website interface ("/api/...") and returns its reply as
// it came. An error that is a refusal (Refused says) is not tried again.
type Caller func(path string, data map[string]any) (json.RawMessage, error)

// ErrStopped is an export the listener stopped. What it fetched is kept,
// and the next one goes on from there where it can.
var ErrStopped = errors.New("export: stopped")

// Failure is an export that stopped short, in words for the listener; what
// it had written before is left as it was.
type Failure struct{ Msg string }

func (f *Failure) Error() string { return f.Msg }

func fail(format string, args ...any) error { return &Failure{Msg: fmt.Sprintf(format, args...)} }

// job is one export under way.
type job struct {
	ctx     context.Context
	call    Caller
	refused func(error) bool
	log     func(string)
	refresh bool
}

func (j *job) logf(format string, args ...any) {
	if j.log != nil {
		j.log(fmt.Sprintf(format, args...))
	}
}

func (j *job) sleep(d time.Duration) error {
	select {
	case <-j.ctx.Done():
		return ErrStopped
	case <-time.After(d):
		return nil
	}
}

// get calls path, trying a failed network twice more, and decodes the
// reply keeping numbers as they were written.
func (j *job) get(path string, data map[string]any) (map[string]any, error) {
	var last error
	for i := 0; i < 3; i++ {
		if j.ctx.Err() != nil {
			return nil, ErrStopped
		}
		raw, err := j.call(path, data)
		if err == nil {
			v, err := decode(raw)
			if err != nil {
				return nil, fail("%s 返回的不是 JSON：%v", path, err)
			}
			m, ok := v.(map[string]any)
			if !ok {
				return nil, fail("%s 返回的不是 JSON 对象", path)
			}
			return m, nil
		}
		if j.refused != nil && j.refused(err) {
			return nil, fail("%s 请求被拒绝：%v", path, err)
		}
		last = err
		if i < 2 {
			j.logf("  网络问题，%d/2 次重试：%v", i+1, err)
			if err := j.sleep(time.Duration(1<<i+1) * time.Second); err != nil {
				return nil, err
			}
		}
	}
	return nil, fail("%s 连续请求失败：%v", path, last)
}

func decode(raw []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err
}

// account returns the UID and nickname of whom the session is.
func (j *job) account() (uid, nickname string, err error) {
	acc, err := j.get("/api/nuser/account/get", nil)
	if err != nil {
		return "", "", err
	}
	p := obj(acc["profile"])
	uid = str(p["userId"])
	if uid == "" {
		return "", "", fail("读不到当前登录账号的 UID，登录可能已失效")
	}
	nickname = str(p["nickname"])
	if nickname == "" {
		nickname = uid
	}
	j.logf("登录账号：%s（UID：%s）", nickname, uid)
	return uid, nickname, nil
}

// ---- reading JSON ----

func obj(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func arr(v any) ([]any, bool) {
	a, ok := v.([]any)
	return a, ok
}

// str is a value as text: numbers as written, nothing for null.
func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func num(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, _ := x.Float64()
		return f != 0
	}
	return true
}

// artists joins a song's singers' names.
func artists(song map[string]any) string {
	list, _ := arr(song["ar"])
	if list == nil {
		list, _ = arr(song["artists"])
	}
	var names []string
	for _, a := range list {
		switch x := a.(type) {
		case string:
			if x != "" {
				names = append(names, x)
			}
		case map[string]any:
			if n := strings.TrimSpace(str(x["name"])); n != "" {
				names = append(names, n)
			}
		}
	}
	return strings.Join(names, " / ")
}

// ---- times ----

// isoLocal is a time in milliseconds (or seconds), local, as
// 2024-05-01T13:22:05+09:30.
func isoLocal(v any) string {
	f, ok := num(v)
	if !ok || f <= 0 || math.IsInf(f, 0) {
		return ""
	}
	var t time.Time
	if f > 1e11 {
		t = time.UnixMilli(int64(f))
	} else {
		t = time.Unix(int64(f), 0)
	}
	return t.In(time.Local).Format("2006-01-02T15:04:05-07:00")
}

func localStamp(v any) string {
	f, ok := num(v)
	if !ok || f <= 0 {
		return ""
	}
	return time.UnixMilli(int64(f)).In(time.Local).Format("2006-01-02 15:04:05")
}

// ---- writing ----

func writeAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var bom = []byte("\uFEFF")

func writeText(path, text string, withBOM bool) error {
	b := []byte(text)
	if withBOM {
		b = append(append([]byte{}, bom...), b...)
	}
	return writeAtomic(path, b)
}

func writeJSON(path string, v any) error {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(v); err != nil {
		return err
	}
	return writeAtomic(path, buf.Bytes())
}

// excelSafe keeps Excel from taking text for a formula when it opens the
// CSV.
func excelSafe(s string) string {
	if t := strings.TrimLeft(s, " \t\r\n"); t != "" && strings.ContainsRune("=+-@", rune(t[0])) {
		return "'" + s
	}
	return s
}

func csvCell(s string) string {
	if strings.ContainsAny(s, "\",\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}

// writeCSV writes rows as Excel opens them: UTF-8 with its mark, CRLF.
func writeCSV(path string, fields []string, rows []map[string]string, safe bool) error {
	var b strings.Builder
	b.WriteString("\uFEFF")
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(csvCell(f))
	}
	b.WriteString("\r\n")
	for _, r := range rows {
		for i, f := range fields {
			if i > 0 {
				b.WriteByte(',')
			}
			v := r[f]
			if safe {
				v = excelSafe(v)
			}
			b.WriteString(csvCell(v))
		}
		b.WriteString("\r\n")
	}
	return writeAtomic(path, []byte(b.String()))
}

var unsafeName = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

func fileName(name, id string) string {
	t := strings.TrimRight(unsafeName.ReplaceAllString(name, "_"), " .")
	r := []rune(t)
	if len(r) > 60 {
		t = string(r[:60])
	}
	if t == "" {
		t = "未命名歌单"
	}
	return t + "_" + id + ".csv"
}
