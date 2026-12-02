// Package platform is what nclip asks of the operating system: the clipboard,
// the key store of the logged-in user, and the console. Windows is the only
// system it is written for so far; elsewhere the clipboard and the key store
// answer ErrUnsupported, so the rest of the code builds and its tests run.
package platform

import (
	"errors"
	"os"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrUnsupported: this system has no clipboard watcher or key store yet.
var ErrUnsupported = errors.New("nclip runs on Windows only so far")

// Copy is what was on the clipboard at one copy.
type Copy struct {
	Text   string   // the text, if the copy has any
	Files  []string // the paths of copied files
	PNG    []byte   // a picture, as a PNG file
	Width  int
	Height int
	Marked bool   // the copying program flagged it as confidential, as password managers do
	Own    bool   // nclip put it there itself
	App    string // the program that owned the clipboard, e.g. "firefox"
	Title  string // the title of the window in front
}

// IsPiped reports whether a standard stream is a pipe or a file rather than
// a terminal (or nothing at all).
func IsPiped(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice == 0
}

// decodeUnicode reads piped bytes that say what they are: UTF-8, with or
// without a byte order mark, or UTF-16 with one.
func decodeUnicode(b []byte) (string, bool) {
	switch {
	case len(b) >= 3 && b[0] == 0xEF && b[1] == 0xBB && b[2] == 0xBF:
		b = b[3:]
	case len(b) >= 2 && len(b)%2 == 0 && (b[0] == 0xFF && b[1] == 0xFE || b[0] == 0xFE && b[1] == 0xFF):
		big := b[0] == 0xFE
		u := make([]uint16, 0, len(b)/2-1)
		for i := 2; i < len(b); i += 2 {
			if big {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			} else {
				u = append(u, uint16(b[i+1])<<8|uint16(b[i]))
			}
		}
		return string(utf16.Decode(u)), true
	}
	if utf8.Valid(b) {
		return string(b), true
	}
	return "", false
}

// appName turns a program's path into the name used in #app: tags:
// "C:\Program Files\Mozilla Firefox\firefox.exe" is "firefox".
func appName(path string) string {
	name := path[strings.LastIndexAny(path, `\/`)+1:]
	name = strings.ToLower(name)
	name = strings.TrimSuffix(name, ".exe")
	return strings.Join(strings.Fields(name), "-")
}
