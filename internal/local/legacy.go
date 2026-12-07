package local

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/simplifiedchinese"
)

// Tags said to be Latin-1, ID3v2's encoding 0, and every ID3v1 tag, are
// often in the system's own code page instead: GBK, as Chinese tag editors
// write them, or Shift-JIS, read as UTF-8 they were all question marks
// (fork). legacyText reads them as what they decode cleanly as: UTF-8,
// then GBK, then Shift-JIS, and as Latin-1 when none does.
func legacyText(b []byte) string {
	b = []byte(strings.TrimRight(string(b), "\x00"))
	if utf8.Valid(b) {
		return string(b)
	}
	gbk, gok := decodeClean(b, simplifiedchinese.GBK.NewDecoder().Bytes)
	sjis, sok := decodeClean(b, japanese.ShiftJIS.NewDecoder().Bytes)
	switch {
	case gok && sok && !hasKana(gbk) && hasKana(sjis):
		// Japanese, as a Japanese system wrote it: in GBK, its kana
		// would read as rare characters.
		return sjis
	case gok:
		return gbk
	case sok:
		return sjis
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// decodeClean is b decoded, if it decodes without a character it could not
// read or one no tag would hold.
func decodeClean(b []byte, decode func([]byte) ([]byte, error)) (string, bool) {
	d, err := decode(b)
	if err != nil {
		return "", false
	}
	s := string(d)
	for _, r := range s {
		if r == utf8.RuneError || unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' || r >= 0xe000 && r <= 0xf8ff {
			return "", false
		}
	}
	return s, true
}

// hasKana reports whether s has kana, the full-width ones of Japanese text.
func hasKana(s string) bool {
	for _, r := range s {
		if r >= 0x3041 && r <= 0x30ff {
			return true
		}
	}
	return false
}

// Garbled reports whether s holds what reading a tag as UTF-8 that was not
// made of it, ?, as files indexed before legacyText were: such a file is
// read again.
func Garbled(s string) bool {
	return strings.ContainsRune(s, utf8.RuneError)
}

// NameFromFile is the artist and title Read gives a file with no tags of
// them, from its name: "artist - title", or the title alone. Either may be
// the other way round: names are written both ways.
func NameFromFile(path string) (artist, title string) {
	s := &Song{Path: path}
	infer(s)
	return s.Artist, s.Title
}
