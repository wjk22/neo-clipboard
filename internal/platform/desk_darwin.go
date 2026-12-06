//go:build darwin && cgo

package platform

/*
#include "cocoa_darwin.h"
*/
import "C"

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Desk is nclipd's place on a Mac: it hears every copy and the hotkey, it
// has the icon in the menu bar, and it knows which program is in front. Set
// the fields, then call Run. What Desk calls, it calls from several
// goroutines; Copied always from the same one, and Menu on the main thread.
//
// The application itself, which is what runs on the main thread, is the
// window library's: Run is for another goroutine.
type Desk struct {
	Hotkey  Hotkey                                          // the hotkey that opens the popup; none if Key is empty
	MaxText int                                             // a copied text of more bytes than this is not taken; 0 for any
	Copied  func(Copy) bool                                 // something was copied
	Open    func()                                          // the hotkey was pressed, the icon clicked, or nclipd started a second time
	Menu    func() []Item                                   // the icon was right-clicked: what its menu offers
	Trouble func(string)                                    // something that is worth a line in the log
	Front   func(own bool)                                  // another program came to the front: nclipd itself, or not
	Placed  func(view uintptr, popup, work image.Rectangle) // the popup's window is on a screen that leaves work to programs

	quit chan struct{}
	once sync.Once

	mu      sync.Mutex
	tip     string
	paused  bool
	started bool
	front   int // the last program in front that is not nclipd, by its process number
	items   []Item
	changed func(error) // is told how the change of the hotkey went
}

// desk is the one Desk of this process: what macOS calls back has no other
// way to it.
var desk *Desk

// Run hears copies, the hotkey and the icon until Quit is called or the
// session ends. It does not return before.
func (d *Desk) Run() error {
	d.quit = make(chan struct{})
	desk = d
	C.nclipStart()
	d.mu.Lock()
	d.started = true
	tip, paused := d.tip, d.paused
	d.mu.Unlock()
	d.SetTray(tip, paused)
	if d.Hotkey.Key != "" {
		d.SetHotkey(d.Hotkey, func(err error) {
			if err != nil {
				d.Trouble("no hotkey: " + err.Error())
			}
		})
	}
	go opened(d.open)
	go d.watch()
	// The session's end and ./install ask nclipd to go.
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	select {
	case <-d.quit:
	case <-asked:
	}
	return nil
}

// every is how often the watcher asks the clipboard for its change count.
// macOS tells no program of a copy; the count is what it offers, and what
// every clipboard history on a Mac goes by. Two copies within this time are
// one change to the watcher, and it is the second that is recorded.
const every = 200 * time.Millisecond

// watch hears the copies: it looks at the change count, and reads the
// clipboard when the count is another.
func (d *Desk) watch() {
	board := pasteboard{}
	last := board.count()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-d.quit:
			return
		case <-tick.C:
		}
		if board.count() == last {
			continue
		}
		c, count, ok := board.read(d.MaxText)
		last = count // one that changed while it was read is another count again, and read at the next tick
		if ok && d.Copied != nil {
			d.Copied(c)
		}
	}
}

func (d *Desk) open() {
	if d.Open != nil {
		d.Open()
	}
}

//export goHotkey
func goHotkey() { go desk.open() }

//export goHotkeySet
func goHotkeySet(status C.int) {
	desk.mu.Lock()
	changed := desk.changed
	desk.changed = nil
	desk.mu.Unlock()
	if changed == nil {
		return
	}
	var err error
	if status != 0 {
		err = fmt.Errorf("macOS did not take the hotkey (%d)", int(status))
	}
	go changed(err)
}

//export goTrayClick
func goTrayClick() { go desk.open() }

// goTrayMenu shows the icon's menu; macOS stays in it until it is closed.
//
//export goTrayMenu
func goTrayMenu() {
	if desk.Menu == nil {
		return
	}
	items := desk.Menu()
	desk.mu.Lock()
	desk.items = items
	desk.mu.Unlock()
	C.nclipMenuBegin()
	for i, item := range items {
		text := C.CString(item.Text)
		C.nclipMenuAdd(C.int(i), text, C.int(b2i(item.Checked)), C.int(b2i(item.Line)), C.int(b2i(item.Grey)))
		C.free(unsafe.Pointer(text))
	}
	C.nclipMenuShow()
}

//export goMenuChoice
func goMenuChoice(number C.int) {
	desk.mu.Lock()
	var do func()
	if i := int(number); i >= 0 && i < len(desk.items) {
		do = desk.items[i].Do
	}
	desk.mu.Unlock()
	if do != nil {
		go do()
	}
}

//export goActivated
func goActivated(pid C.int) {
	own := int(pid) == os.Getpid()
	desk.mu.Lock()
	if !own {
		desk.front = int(pid)
	}
	desk.mu.Unlock()
	if desk.Front != nil {
		go desk.Front(own)
	}
}

//export goPlaced
func goPlaced(view C.uintptr_t, x, y, w, h, wx, wy, ww, wh C.int) {
	if desk.Placed != nil {
		go desk.Placed(uintptr(view), image.Rect(int(x), int(y), int(x+w), int(y+h)), image.Rect(int(wx), int(wy), int(wx+ww), int(wy+wh)))
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// The keys of a keyboard as macOS numbers them, by where they are on it.
var keyCodes = map[string]int{
	"A": 0, "S": 1, "D": 2, "F": 3, "H": 4, "G": 5, "Z": 6, "X": 7, "C": 8, "V": 9, "B": 11, "Q": 12, "W": 13, "E": 14, "R": 15,
	"Y": 16, "T": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "9": 25, "7": 26, "8": 28, "0": 29, "O": 31, "U": 32,
	"I": 34, "P": 35, "L": 37, "J": 38, "K": 40, "N": 45, "M": 46, "SPACE": 49, "`": 50,
	"F1": 122, "F2": 120, "F3": 99, "F4": 118, "F5": 96, "F6": 97, "F7": 98, "F8": 100, "F9": 101, "F10": 109, "F11": 103, "F12": 111,
	"F13": 105, "F14": 107, "F15": 113, "F16": 106, "F17": 64, "F18": 79, "F19": 80, "F20": 90,
}

// SetHotkey makes another hotkey open the popup. It may be called from
// anywhere; changed is called with how that went. Win in a hotkey is the
// Command key of a Mac, Alt its Option key.
func (d *Desk) SetHotkey(h Hotkey, changed func(error)) {
	code, ok := keyCodes[h.Key]
	if !ok {
		changed(errors.New("a Mac's keyboard has no " + h.Key + " key"))
		return
	}
	const command, shift, option, control = 0x0100, 0x0200, 0x0800, 0x1000
	held := 0
	for _, key := range []struct {
		is   bool
		mask int
	}{{h.Win, command}, {h.Shift, shift}, {h.Alt, option}, {h.Ctrl, control}} {
		if key.is {
			held |= key.mask
		}
	}
	d.mu.Lock()
	d.Hotkey, d.changed = h, changed
	d.mu.Unlock()
	C.nclipSetHotkey(C.int(code), C.int(held))
}

// SetTray sets what the icon in the menu bar says when pointed at, and
// whether it shows that recording is paused. It may be called from anywhere.
func (d *Desk) SetTray(tip string, paused bool) {
	d.mu.Lock()
	d.tip, d.paused = tip, paused
	started := d.started
	d.mu.Unlock()
	if !started {
		return
	}
	var file bytes.Buffer
	if err := png.Encode(&file, trayIcon(44, paused)); err != nil {
		return
	}
	says := C.CString(tip)
	defer C.free(unsafe.Pointer(says))
	C.nclipTray(unsafe.Pointer(&file.Bytes()[0]), C.long(file.Len()), says)
}

// Quit ends Run. It may be called from anywhere.
func (d *Desk) Quit() { d.once.Do(func() { close(d.quit) }) }

// Target is the program a paste is meant for, by its process number: the
// last one in front that is not nclipd. 0 if macOS named none.
func (d *Desk) Target() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.front
}

// Place puts the popup's window at the mouse pointer, at a size, in front
// and with the keyboard; Placed is told where it is. view is the window's
// view, as the window library names it.
func (d *Desk) Place(view uintptr, size image.Point) {
	C.nclipPlace(C.uintptr_t(view), C.int(size.X), C.int(size.Y))
}

// Move gives the popup's window another place and size, counted from the
// upper left corner of the first screen.
func (d *Desk) Move(view uintptr, to image.Rectangle) {
	C.nclipMove(C.uintptr_t(view), C.int(to.Min.X), C.int(to.Min.Y), C.int(to.Dx()), C.int(to.Dy()))
}

// Away takes the popup's window off the screen and nclipd out of the way:
// the program that was in front before the popup is in front again.
func (d *Desk) Away(view uintptr) { C.nclipAway(C.uintptr_t(view)) }

// Notify shows a message. A Mac has no notification for a program that is
// not an app with a name macOS knows it by; nclip shows a few words of its
// own at the top of the screen, which go by themselves.
func (d *Desk) Notify(title, message string) { hint(title, message, 12) }

// Hint shows a quiet message that comes and goes by itself.
func (d *Desk) Hint(title, message string) { hint(title, message, 4) }

func hint(title, message string, seconds float64) {
	head, body := C.CString(title), C.CString(message)
	defer C.free(unsafe.Pointer(head))
	defer C.free(unsafe.Pointer(body))
	C.nclipHint(head, body, C.double(seconds))
}

// DarkMode reports whether macOS is set to its dark look.
func (d *Desk) DarkMode() bool { return C.nclipDark() != 0 }

// SetClipboard puts a text, files or a picture on the clipboard with
// nclip's own marker, so the watcher doesn't record it a second time.
// Private keeps it out of other clipboard histories. It returns the mark
// this write has, and the change count the clipboard has with it.
func (d *Desk) SetClipboard(c Clip) (Mark, uint32, error) {
	var mark Mark
	copy(mark[:], make32())
	count, err := pasteboard{}.write(c, mark)
	return mark, uint32(count), err
}

// Trusted reports whether macOS lets nclipd type: whether it is switched on
// under Privacy & Security, Accessibility.
func (d *Desk) Trusted() bool { return C.nclipTrusted(0) != 0 }

// Ask has macOS show its own dialog that says nclipd would like to control
// this computer, and leads to that setting.
func (d *Desk) Ask() { C.nclipTrusted(1) }

// PasteInto types Cmd+V into the target program, if everything is still as
// it was when the entry went onto the clipboard: the target in front, the
// clipboard still nclip's write with the given mark and at the given change
// count, and no key held that would make another shortcut of Cmd+V.
// Otherwise it types nothing and says why; with ErrRefused, macOS does not
// let nclipd type.
//
// macOS gives no way to type into one program only: the keys go to the one
// in front. Where the popup was called from no program, nothing is typed.
func (d *Desk) PasteInto(target int, sequence uint32, mark Mark) error {
	return macTyping{
		trusted:  d.Trusted,
		held:     func() bool { return C.nclipHeld() != 0 },
		front:    func() int { return int(C.nclipFront()) },
		sequence: func() uint32 { return uint32(pasteboard{}.count()) },
		mine:     pasteboard{}.mine,
		send:     func() { C.nclipCmdV() },
		wait:     time.Sleep,
		refused:  ErrRefused,
	}.paste(target, sequence, mark)
}

// HotkeyName is a hotkey as a Mac's keyboard words it.
func HotkeyName(h Hotkey) string {
	s := h.String()
	s = strings.ReplaceAll(s, "Win+", "Cmd+")
	return strings.ReplaceAll(s, "Alt+", "Option+")
}
