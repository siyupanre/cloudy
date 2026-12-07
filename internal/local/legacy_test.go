package local

import (
	"testing"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// Tags in the system's code page, GBK or Shift-JIS, read as written;
// Latin-1 that is Latin-1 stays it.
func TestLegacyText(t *testing.T) {
	gbk, _ := simplifiedchinese.GBK.NewEncoder().String("朱砂")
	sj, _ := japanese.ShiftJIS.NewEncoder().String("エイミー")
	gk, _ := simplifiedchinese.GBK.NewEncoder().String("エイミー")
	for _, c := range []struct{ in, want string }{
		{gbk, "朱砂"}, {gk, "エイミー"}, {"plain", "plain"}, {"已经是UTF-8", "已经是UTF-8"},
		{"Beyonc\xe9", "Beyoncé"}, {"Caf\xe9 del Mar", "Café del Mar"}, {gbk + "\x00\x00", "朱砂"},
	} {
		if got := legacyText([]byte(c.in)); got != c.want {
			t.Errorf("%q: %q, want %q", c.in, got, c.want)
		}
	}
	_ = sj
	if got := legacyText([]byte(sj)); got != "エイミー" {
		t.Errorf("shift-jis: %q", got)
	}
}
