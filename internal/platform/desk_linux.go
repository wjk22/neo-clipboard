package platform

import (
	"bufio"
	"errors"
	"image"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
)

// Desk is nclipd's place on the desktop: it hears every copy and the
// hotkey, it has the icon in the tray, and it knows from KWin which window
// is in front. Set the fields, then call Run. What Desk calls, it calls
// from several goroutines; Copied always from the same one.
type Desk struct {
	Name    string                                           // tells this watcher from one for another history
	Hotkey  Hotkey                                           // the hotkey nclip asks the desktop for the first time; none if Key is empty
	MaxText int                                              // a copied text of more bytes than this is not taken; 0 for any
	Copied  func(Copy) bool                                  // something was copied; it says whether that may stay on the clipboard when its program is gone
	Open    func()                                           // the hotkey was pressed, the icon clicked, or nclipd started a second time
	Menu    func() []Item                                    // the icon was right-clicked: what its menu offers
	Trouble func(string)                                     // something that is worth a line in the log
	Front   func(Window)                                     // another window came to the front, or the one in front has another title
	Placed  func(popup, work image.Rectangle, ratio float64) // KWin put the popup's window somewhere on a screen that leaves work to programs
	Token   string                                           // the leave to type that an earlier run got from the desktop, if it got one
	Keep    func(token string)                               // the leave for the next run, to be remembered

	quit   chan struct{}
	once   sync.Once
	bus    *session
	tray   *tray
	unload func()

	mu      sync.Mutex
	board   *board
	tip     string
	paused  bool
	now     Window          // the window in front
	front   Window          // the last one in front that is a window to paste into
	watched bool            // KWin tells which window is in front
	keys    string          // the hotkey, as the desktop words it
	hotkeys dbus.ObjectPath // the portal's session the hotkey belongs to
	typing  dbus.ObjectPath // the portal's session nclip types through, once there is one
	asking  sync.Mutex      // one question to the person at a time
}

// second hears a second start of nclipd for the same history, and single is
// the name this watcher has among those for other histories.
var (
	second net.Listener
	single = "nclipd-" + strconv.Itoa(os.Getpid())
)

// Single reports whether this is the only nclipd for a history. A second
// one asks the first to bring up its popup: starting nclip from the
// desktop's menu opens it.
func Single(name string) bool {
	l, err := net.Listen("unix", "@"+name)
	if err != nil {
		if c, err := net.Dial("unix", "@"+name); err == nil {
			c.Write([]byte("open\n"))
			c.Close()
		}
		return false
	}
	second, single = l, name
	return true
}

// Run hears copies, the hotkey and the tray icon until Quit is called, or
// until the desktop is gone. It does not return before.
func (d *Desk) Run() error {
	d.quit = make(chan struct{})
	b, err := openBoard(d.MaxText)
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.board = b
	d.mu.Unlock()
	gone := make(chan error, 1)
	go func() { gone <- d.watch() }()
	if s, err := openSession(); err != nil {
		d.Trouble("no hotkey and no tray icon, the session bus does not answer: " + err.Error())
	} else {
		d.bus = s
		d.desktop()
	}
	if second != nil {
		go func() {
			for {
				c, err := second.Accept()
				if err != nil {
					return
				}
				if line, _ := bufio.NewReader(c).ReadString('\n'); strings.TrimSpace(line) == "open" && d.Open != nil {
					go d.Open()
				}
				c.Close()
			}
		}()
	}
	// The session's end and ./install ask nclipd to go.
	asked := make(chan os.Signal, 1)
	signal.Notify(asked, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	select {
	case <-d.quit:
	case <-asked:
	case err = <-gone:
	}
	if d.unload != nil {
		d.unload()
	}
	return err
}

// watch hears the copies. When KWin is started anew the clipboard's
// connection ends with it; it is made again, for as long as a minute.
func (d *Desk) watch() error {
	for {
		d.mu.Lock()
		b := d.board
		d.mu.Unlock()
		lost := b.watch(d.copied)
		b.close()
		for tries := 0; ; tries++ {
			time.Sleep(2 * time.Second)
			again, err := openBoard(d.MaxText)
			if err == nil {
				d.mu.Lock()
				d.board = again
				d.mu.Unlock()
				break
			}
			if tries == 30 {
				return lost
			}
		}
	}
}

// copied is a copy, with the window that was in front when it was made:
// Wayland does not say which program copied.
func (d *Desk) copied(c Copy) bool {
	d.mu.Lock()
	from := d.front
	d.mu.Unlock()
	c.App, c.Title = program(from.Class), from.Title
	return d.Copied != nil && d.Copied(c)
}

// program is the name a window's program has in #app: tags: the last part
// of its name on the desktop, so "org.kde.kate" is "kate".
func program(class string) string {
	return appName(class[strings.LastIndex(class, ".")+1:])
}

// desktop sets up what goes over the session bus: the tray icon, KWin's
// script and the hotkey.
func (d *Desk) desktop() {
	d.mu.Lock()
	tip, paused := d.tip, d.paused
	d.mu.Unlock()
	var err error
	if d.tray, err = newTray(d.bus, tip, paused, d.open, d.Menu); err != nil {
		d.Trouble("no tray icon: " + err.Error())
	}
	if d.unload, err = d.bus.kwin(single, d.fronted, d.placed); err != nil {
		d.Trouble("KWin took no script, so the popup comes up where the desktop puts it, and nclip does not know which window is in front: " + err.Error())
	}
	if d.Hotkey.Key == "" {
		return
	}
	// The desktop keeps one hotkey for nclip: the first watcher has it.
	if reply, err := d.bus.conn.RequestName(AppID, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		d.Trouble("the hotkey is taken: another nclipd has it. This one opens from its tray icon.")
		return
	}
	// The first time, KDE asks the person whether nclip may have its
	// hotkey; nothing else waits for that.
	go func() {
		handle, err := d.bus.hotkey(d.Hotkey, d.open, func(keys string) {
			d.mu.Lock()
			d.keys = keys
			d.mu.Unlock()
		})
		if err != nil {
			d.Trouble("no hotkey: " + err.Error())
			return
		}
		d.mu.Lock()
		d.hotkeys = handle
		d.mu.Unlock()
	}()
}

func (d *Desk) open() {
	if d.Open != nil {
		d.Open()
	}
}

func (d *Desk) fronted(w Window) {
	d.mu.Lock()
	d.now, d.watched = w, true
	if w.Kind == "window" {
		d.front = w
	}
	d.mu.Unlock()
	if d.Front != nil {
		d.Front(w)
	}
}

func (d *Desk) placed(popup, work image.Rectangle, ratio float64) {
	if d.Placed != nil {
		d.Placed(popup, work, ratio)
	}
}

// Watched reports whether KWin tells nclipd which window is in front and
// puts its window where it is asked to.
func (d *Desk) Watched() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.watched
}

// Target is the window a paste is meant for: the last one in front that is
// not nclip's own, and neither the desktop nor a panel.
func (d *Desk) Target() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.front.ID
}

// Keys is the hotkey as the desktop has it and words it, or "" while it
// has none.
func (d *Desk) Keys() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.keys
}

// ChangeHotkey opens the desktop's own page for nclip's hotkey, where it
// is changed.
func (d *Desk) ChangeHotkey() error {
	d.mu.Lock()
	handle := d.hotkeys
	d.mu.Unlock()
	if d.bus == nil || handle == "" {
		return errors.New("the desktop has given nclip no hotkey")
	}
	return d.bus.portal.Call(shortcuts+".ConfigureShortcuts", 0, handle, "", map[string]dbus.Variant{}).Err
}

// SetTray sets what the tray icon says when pointed at, and whether it
// shows that recording is paused. It may be called from anywhere.
func (d *Desk) SetTray(tip string, paused bool) {
	d.mu.Lock()
	d.tip, d.paused = tip, paused
	d.mu.Unlock()
	if d.tray != nil {
		d.tray.set(tip, paused)
	}
}

// Quit ends Run. It may be called from anywhere.
func (d *Desk) Quit() { d.once.Do(func() { close(d.quit) }) }

// Notify shows a message that stays until it is read.
func (d *Desk) Notify(title, message string) {
	if d.bus != nil {
		d.bus.notify(title, message, false)
	}
}

// Hint shows a quiet message that comes and goes by itself.
func (d *Desk) Hint(title, message string) {
	if d.bus != nil {
		d.bus.notify(title, message, true)
	}
}

// DarkMode reports whether the desktop is set to its dark look.
func (d *Desk) DarkMode() bool { return d.bus != nil && d.bus.dark() }

// SetClipboard puts a text, files or a picture on the clipboard with
// nclip's own marker, so the watcher doesn't record it a second time, and
// keeps offering it until something else is copied. Private keeps it out of
// KDE's own clipboard history. It returns the mark this write has.
func (d *Desk) SetClipboard(c Clip) (Mark, error) {
	d.mu.Lock()
	b := d.board
	d.mu.Unlock()
	if b == nil {
		return Mark{}, ErrUnsupported
	}
	return b.put(c)
}

// ClipboardSequence counts the changes of the clipboard.
func (d *Desk) ClipboardSequence() uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.board.changes.Load()
}

// Forget gives up the leave to type: the session is closed, and the next
// PasteInto asks the person again.
func (d *Desk) Forget() {
	d.mu.Lock()
	handle := d.typing
	d.typing, d.Token = "", ""
	d.mu.Unlock()
	if handle != "" && d.bus != nil {
		d.bus.conn.Object(portalName, handle).Call("org.freedesktop.portal.Session.Close", 0)
	}
}

// PasteInto types Ctrl+V into the target window, if everything is still as
// it was when the entry went onto the clipboard: the target in front, and
// the clipboard still nclip's write with the given mark, unchanged since
// the given sequence number was read. Otherwise it types nothing and says
// why.
//
// The typing goes through the desktop's RemoteDesktop portal. The first
// time, KDE asks the person whether nclip may; with ErrRefused the answer
// was no. The leave is kept, by Keep, so that it is asked once.
//
// Wayland gives no way to type into one window only: the keys go to the
// window in front. Where KWin does not tell which that is, or the popup was
// called from no window, nothing is typed and nobody is asked.
func (d *Desk) PasteInto(target string, sequence uint32, mark Mark) error {
	if d.bus == nil {
		return errors.New("the session bus does not answer, so nothing was typed; the entry is on the clipboard")
	}
	var handle dbus.ObjectPath
	return plasmaTyping{
		watched: d.Watched,
		front: func() string {
			d.mu.Lock()
			defer d.mu.Unlock()
			return d.now.ID
		},
		leave: func() (err error) {
			handle, err = d.leave()
			return err
		},
		sequence: d.ClipboardSequence,
		mine: func(mark Mark) error {
			d.mu.Lock()
			b := d.board
			d.mu.Unlock()
			return b.mine(mark)
		},
		send: func() error {
			err := d.bus.ctrlV(handle)
			if err != nil {
				// That session is of no use: the next paste opens another,
				// with the leave that is kept.
				d.mu.Lock()
				if d.typing == handle {
					d.typing = ""
				}
				d.mu.Unlock()
			}
			return err
		},
		wait: time.Sleep,
	}.paste(target, sequence, mark)
}

// leave is the portal's session nclip types through. The first one is
// opened here, which is when KDE asks the person.
func (d *Desk) leave() (dbus.ObjectPath, error) {
	d.asking.Lock()
	defer d.asking.Unlock()
	d.mu.Lock()
	handle, token := d.typing, d.Token
	d.mu.Unlock()
	if handle != "" {
		return handle, nil
	}
	handle, token, err := d.bus.typist(token, func() {
		d.mu.Lock()
		d.typing = ""
		d.mu.Unlock()
	})
	if err != nil {
		return "", err
	}
	d.mu.Lock()
	d.typing, d.Token = handle, token
	d.mu.Unlock()
	if d.Keep != nil {
		d.Keep(token)
	}
	return handle, nil
}

// plasmaTyping is what pasting asks of the desktop. Plasma answers in Desk; the
// tests have a desktop of their own.
type plasmaTyping struct {
	watched  func() bool      // KWin tells which window is in front
	front    func() string    // the window in front
	leave    func() error     // gets the desktop's leave to type, which asks the person the first time
	sequence func() uint32    // counts the changes of the clipboard
	mine     func(Mark) error // nil if what is on the clipboard is nclip's write with this mark
	send     func() error     // types Ctrl+V into the window in front
	wait     func(time.Duration)
}

var (
	errNoTarget = errors.New("nclip can't tell which window to paste into, so nothing was typed; the entry is on the clipboard")
	errFront    = errors.New("another window came to the front, so nothing was typed; the entry is on the clipboard")
)

// paste types Ctrl+V if the target window is in front and the clipboard is
// still the write with the mark. That the desktop lets nclip type says
// nothing about where the keys go: without a target, or without KWin
// telling which window is in front, nothing is typed, and the person is not
// asked for a leave that would not be used. Both are looked at again after
// the question, which can be up for a while, and right before the keys.
func (t plasmaTyping) paste(target string, sequence uint32, mark Mark) error {
	if !t.watched() || target == "" {
		return errNoTarget
	}
	if err := t.leave(); err != nil {
		return err
	}
	for tries := 0; t.front() != target; tries++ {
		if tries == 150 {
			return errFront
		}
		t.wait(10 * time.Millisecond)
	}
	t.wait(40 * time.Millisecond) // the window takes the keyboard
	if err := t.mine(mark); err != nil {
		return err
	}
	switch {
	case t.sequence() != sequence:
		return errChanged
	case !t.watched():
		return errNoTarget
	case t.front() != target:
		return errFront
	}
	return t.send()
}
