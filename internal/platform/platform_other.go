//go:build !windows

package platform

import (
	"os"
	"strings"
)

func Protect([]byte) ([]byte, error)   { return nil, ErrUnsupported }
func Unprotect([]byte) ([]byte, error) { return nil, ErrUnsupported }

func UserName() string {
	name := os.Getenv("USER")
	if name == "" {
		name = "me"
	}
	return strings.ToLower(name)
}

func Single(string) bool                  { return true }
func Start(string) error                  { return ErrUnsupported }
func SetClipboardText(string, bool) error { return ErrUnsupported }
func SetClipboard(Clip) (Mark, error)     { return Mark{}, ErrUnsupported }
func ForegroundTitle() string             { return "" }

func IsTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func Width(*os.File) int          { return 0 }
func EnableColor(f *os.File) bool { return IsTerminal(f) }

func DecodeInput(b []byte) string {
	if s, ok := decodeUnicode(b); ok {
		return s
	}
	return strings.ToValidUTF8(string(b), "�")
}

func ReadText([]byte) (string, error) { return "", ErrUnsupported }

func Autostart() bool         { return false }
func SetAutostart(bool) error { return ErrUnsupported }
func OpenFolder(string) error { return ErrUnsupported }
func EditFile(string) error   { return ErrUnsupported }
