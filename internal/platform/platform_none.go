//go:build !windows && !linux && !(darwin && cgo)

package platform

import (
	"errors"
	"os"
)

// ErrNoReader: this system has nothing that reads the text in pictures.
var ErrNoReader = errors.New("nothing here reads the text in pictures")

// LineEnd is what ends a line of a text nclip puts on the clipboard.
const LineEnd = "\n"

func Protect([]byte) ([]byte, error)   { return nil, ErrUnsupported }
func Unprotect([]byte) ([]byte, error) { return nil, ErrUnsupported }

func Single(string) bool                  { return true }
func Start(string) error                  { return ErrUnsupported }
func SetClipboardText(string, bool) error { return ErrUnsupported }
func ForegroundTitle() string             { return "" }
func Hold() bool                          { return false }
func Width(*os.File) int                  { return 0 }

func ReadText([]byte) (string, error) { return "", ErrUnsupported }

func Autostart() bool         { return false }
func SetAutostart(bool) error { return ErrUnsupported }
func OpenFolder(string) error { return ErrUnsupported }
func EditFile(string) error   { return ErrUnsupported }

// Setup is for systems whose installer asks something of nclipd itself.
func Setup([]string) (bool, error) { return false, nil }
