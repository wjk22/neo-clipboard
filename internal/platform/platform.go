// Package platform is what nclip asks of the operating system: the clipboard,
// the key store of the logged-in user, and the console. It is written for
// Windows, for Linux with KDE Plasma, and for macOS; elsewhere, and on a Mac
// in a build without cgo, the clipboard and the key store answer
// ErrUnsupported, so the rest of the code builds and its tests run.
package platform

import (
	"bytes"
	"errors"
	"image"
	"os"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrUnsupported: this system has no clipboard watcher or key store yet.
var ErrUnsupported = errors.New("nclip does not run on this system, or was built without what it takes there")

// LockedStore: the user's key store is there, but closed to this run of
// nclip. Why says so in words that go behind "The history is locked:".
type LockedStore struct{ Why string }

func (e *LockedStore) Error() string { return e.Why }

// Copy is what was on the clipboard at one copy.
type Copy struct {
	Text    string   // the text, if the copy has any
	HTML    []byte   // the text as "HTML Format", as the copying program wrote it, if it offered one
	RTF     []byte   // and as "Rich Text Format"
	Files   []string // the paths of copied files
	PNG     []byte   // a picture, as a PNG file
	Width   int
	Height  int
	TooLong bool      // it is a text over the limit: none of it was taken
	LeftOut []string  // the forms of the text that were too long to keep, by their names
	Marked  bool      // the copying program flagged it as confidential, as password managers do
	Own     bool      // nclip put it there itself
	App     string    // the program that owned the clipboard, e.g. "firefox"
	Title   string    // the title of the window in front
	At      time.Time // when nclip began to take it off the clipboard
}

// RichLimit is how long a text's HTML or RTF may be, for a text that may be
// limit bytes long itself. Such a form is many times its text: a table's
// HTML names fonts, borders and colours for every cell.
func RichLimit(limit int) int { return 8 * limit }

// upToZero is a text form of the clipboard without the zero that ends it and
// whatever the memory holds behind that.
func upToZero(b []byte) []byte {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		return b[:i]
	}
	return b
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

// Clip is what nclip puts on the clipboard: a text, or files, or a picture.
type Clip struct {
	Text    string
	HTML    []byte   // the text as "HTML Format", as it was copied; for programs that take a table as a table
	RTF     []byte   // and as "Rich Text Format"
	Files   []string // files by their paths; programs that take no files get the paths as text
	PNG     []byte   // a picture, as a PNG file
	Private bool     // keep it out of Windows' clipboard history and other clipboard managers
}

// Mark tells one write of nclip to the clipboard from every other: random
// bytes that are on the clipboard as the content of nclip's marker.
type Mark [16]byte

// form is one of the forms in which something is on the clipboard: a
// clipboard format and the bytes in it.
type form struct {
	format uintptr
	bytes  []byte
}

// publish hands the forms of one copy to the clipboard, in their order. When
// one of them is refused the clipboard is emptied: half a copy, a secret
// without what keeps it out of other histories, must not stay there.
func publish(forms []form, set func(form) error, empty func()) error {
	for _, f := range forms {
		if err := set(f); err != nil {
			empty()
			return err
		}
	}
	return nil
}

// MostDPI is as far as nclip's windows grow with a screen's scaling: 125 %,
// which is 120 dots to the inch. On a screen that is scaled further they
// are drawn as at 125 %, and take less of it: at 175 % or 200 % they would
// fill most of a laptop's screen.
const MostDPI = 120

// scaling is the dots to the inch nclip's windows go by, on a screen that
// Windows gives dpi of them.
func scaling(dpi int) int { return max(96, min(dpi, MostDPI)) }

// typing is what pasting asks of the desktop. Windows answers in nclipd; the
// tests have a desktop of their own.
type typing struct {
	held     func() string    // the name of a key that is down, of Shift, Ctrl, Alt and the Windows keys; "" for none
	front    func() uintptr   // the window in front
	sequence func() uint32    // counts the changes of the clipboard
	mine     func(Mark) error // nil if what is on the clipboard is nclip's write with this mark
	send     func() error     // lets go of Shift, Alt and the Windows keys and types Ctrl+V into the window in front
	wait     func(time.Duration)
}

// paste types Ctrl+V into the target window, if everything is still as it
// was when the entry went onto the clipboard: the target in front, the
// clipboard untouched. The clipboard is untouched if it still holds the
// write with the given mark and has not changed since the given sequence
// number was read. The number alone would not do: another nclip can write
// between this one's write and the reading of the number, and the number
// would be that one's. Otherwise it types nothing and says why.
//
// A key held down is no reason to type nothing: Shift is, often for a second
// or two after Shift+Enter, while the person waits for the paste. paste waits
// a moment for such keys to be let go, and then send lets go of them itself.
// It reports the key it found down at the end, if any.
//
// The mark is read first, because reading it opens the clipboard, and that
// can take a moment while another program has it open. The window in front
// and the sequence number are looked at after it, and nothing comes between
// them and the typing.
// Windows gives no way to type into one window only, so a window that comes
// to the front in that very instant can still get the keys.
func (t typing) paste(target uintptr, sequence uint32, mark Mark) (held string, err error) {
	for tries := 0; tries < 70; tries++ {
		if held = t.held(); held == "" {
			break
		}
		t.wait(10 * time.Millisecond)
	}
	t.wait(40 * time.Millisecond) // the window takes the keyboard
	if err := t.mine(mark); err != nil {
		return "", err
	}
	switch {
	case t.front() != target:
		return "", errFront
	case t.sequence() != sequence:
		return "", errChanged
	}
	if down := t.held(); down != "" {
		held = down
	}
	return held, t.send()
}

// errChanged: the clipboard no longer holds what the popup put there.
var errChanged = errors.New("the clipboard was changed meanwhile, so nothing was typed")

var (
	errNoTarget = errors.New("nclip can't tell which window to paste into, so nothing was typed; the entry is on the clipboard")
	errFront    = errors.New("another window came to the front, so nothing was typed; the entry is on the clipboard")
	errHeld     = errors.New("a key was held down, so nothing was typed; the entry is on the clipboard")
)

// macTyping is what pasting asks of macOS. A Mac answers in nclipd; the
// tests have a desktop of their own.
type macTyping struct {
	trusted  func() bool      // macOS lets nclip type: it is switched on under Accessibility
	held     func() bool      // Shift, Control, Option or Command is down
	front    func() int       // the program in front, by its process number
	sequence func() uint32    // the clipboard's change count
	mine     func(Mark) error // nil if what is on the clipboard is nclip's write with this mark
	send     func()           // types Cmd+V, to the program in front
	wait     func(time.Duration)
	refused  error // what is said where macOS does not let nclip type
}

// paste types Cmd+V if the target program is in front again and the
// clipboard is still the write with the mark, at the change count it had
// with it. The keys go to whatever program is in front, so nclip never
// types blind: called from no program, it types nothing, and does not look
// whether it may. It waits for the target to come back to the front, which
// it does when the popup has gone, and for the keys of the popup's own
// shortcut to be let go; all of it is looked at once more behind the
// reading of the mark, and nothing comes between that and the keys.
func (t macTyping) paste(target int, sequence uint32, mark Mark) error {
	if target == 0 {
		return errNoTarget
	}
	if !t.trusted() {
		return t.refused
	}
	for tries := 0; t.front() != target; tries++ {
		if tries == 150 {
			return errFront
		}
		t.wait(10 * time.Millisecond)
	}
	for tries := 0; t.held(); tries++ {
		if tries == 70 {
			return errHeld
		}
		t.wait(10 * time.Millisecond)
	}
	t.wait(40 * time.Millisecond) // the program takes the keyboard
	if err := t.mine(mark); err != nil {
		return err
	}
	switch {
	case t.sequence() != sequence:
		return errChanged
	case t.held():
		return errHeld
	case !t.trusted():
		return t.refused
	case t.front() != target:
		return errFront
	}
	t.send()
	return nil
}

// inward is where a window of a size goes that is to have its upper left
// corner at a point: there, or as far inward as it takes for all of it to be
// in the screen's work area.
func inward(at, size image.Point, work image.Rectangle) image.Rectangle {
	at.X = max(work.Min.X, min(at.X, work.Max.X-size.X))
	at.Y = max(work.Min.Y, min(at.Y, work.Max.Y-size.Y))
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

// Item is a line of the tray icon's menu.
type Item struct {
	Text    string
	Checked bool   // has a check mark
	Choice  bool   // one of several of which one is checked: the mark is a dot
	Line    bool   // not an item but a line between items
	Grey    bool   // shown greyed out: it can't be chosen
	Do      func() // what choosing it does
}

// Hotkey is a key with the keys held with it.
type Hotkey struct {
	Ctrl, Alt, Shift, Win bool
	// Key is A to Z, 0 to 9, F1 to F24, SPACE, or ` for the key left of the 1
	// whatever it types in the keyboard's language.
	Key string
}

// ParseHotkey reads a hotkey as config.json writes it: "Ctrl+`",
// "Ctrl+Alt+V", "Win+Shift+C", "Ctrl+F12". On a Mac, Win is the Command key
// and Alt the Option key, and both may be written by those names.
func ParseHotkey(s string) (Hotkey, error) {
	var h Hotkey
	bad := errors.New("\"" + s + "\" is not a hotkey nclip can use; write it like Ctrl+` or Ctrl+Alt+V or Win+Shift+C or Ctrl+F12")
	parts := strings.Split(strings.ToUpper(strings.ReplaceAll(s, " ", "")), "+")
	for i, p := range parts {
		last := i == len(parts)-1
		switch {
		case !last && (p == "CTRL" || p == "CONTROL"):
			h.Ctrl = true
		case !last && (p == "ALT" || p == "OPTION" || p == "OPT"):
			h.Alt = true
		case !last && p == "SHIFT":
			h.Shift = true
		case !last && (p == "WIN" || p == "WINDOWS" || p == "CMD" || p == "COMMAND"):
			h.Win = true
		case !last:
			return Hotkey{}, bad
		case len(p) == 1 && (p[0] >= 'A' && p[0] <= 'Z' || p[0] >= '0' && p[0] <= '9' || p[0] == '`'):
			h.Key = p
		case p == "SPACE":
			h.Key = p
		case len(p) >= 2 && p[0] == 'F' && functionKey(p[1:]) > 0:
			h.Key = p
		default:
			return Hotkey{}, bad
		}
	}
	// A letter alone, or with Shift, is a key people type.
	if !h.Ctrl && !h.Alt && !h.Win && !strings.HasPrefix(h.Key, "F") || len(h.Key) == 1 && h.Key[0] == 'F' && !h.Ctrl && !h.Alt && !h.Win {
		return Hotkey{}, bad
	}
	return h, nil
}

// String is the hotkey as config.json writes it: "Ctrl+Alt+V".
func (h Hotkey) String() string {
	s := ""
	for _, held := range []struct {
		is   bool
		name string
	}{{h.Ctrl, "Ctrl"}, {h.Alt, "Alt"}, {h.Shift, "Shift"}, {h.Win, "Win"}} {
		if held.is {
			s += held.name + "+"
		}
	}
	if h.Key == "SPACE" {
		return s + "Space"
	}
	return s + h.Key
}

// functionKey is the number of a function key, 1 to 24, or 0.
func functionKey(digits string) int {
	n := 0
	for _, d := range digits {
		if d < '0' || d > '9' || len(digits) > 2 || digits[0] == '0' {
			return 0
		}
		n = n*10 + int(d-'0')
	}
	if n > 24 {
		return 0
	}
	return n
}

// dropFiles is the clipboard's form of a list of files (CF_HDROP): a short
// header, then the paths in UTF-16, each ended by a zero and the list by
// one more.
func dropFiles(paths []string) []byte {
	b := []byte{20, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 0} // DROPFILES: pFiles 20, fWide 1
	for _, p := range paths {
		for _, u := range utf16.Encode([]rune(p + "\x00")) {
			b = append(b, byte(u), byte(u>>8))
		}
	}
	return append(b, 0, 0)
}
