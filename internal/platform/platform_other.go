//go:build !windows

package platform

import (
	"os"
	"strings"
)

func UserName() string {
	name := os.Getenv("USER")
	if name == "" {
		name = "me"
	}
	return strings.ToLower(name)
}

func IsTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func EnableColor(f *os.File) bool { return IsTerminal(f) }

func DecodeInput(b []byte) string {
	if s, ok := decodeUnicode(b); ok {
		return s
	}
	return strings.ToValidUTF8(string(b), "�")
}
