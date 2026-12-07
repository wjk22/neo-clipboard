//go:build darwin && cgo

package main

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"io"
	"log"
	"os"
	"os/exec"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	gio "gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/bip39"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
	"github.com/wjk22/neo-clipboard/internal/ui"
)

// daemon is nclipd at work on a Mac: the desk that hears copies, the hotkey
// and the icon in the menu bar, and the popup.
//
// The popup has one window, made when it is first called and kept for as
// long as nclipd runs: it is taken off the screen when the popup goes and
// put back, at the mouse pointer and with the keyboard, when it is called
// again. nclipd is a background program without an icon in the Dock; when
// its popup goes, the program that was in front before is in front again.
// The panel is no window beside the popup's but the other half of the same
// one, as on Plasma: the window is made wider by what the panel wants, to
// the side that has more room, and narrow again when the panel goes. So the
// two are always beside each other, and neither is ever over the other.
//
// The desk's calls come from goroutines of their own, and the window's
// events are taken in loop. The application, which macOS wants on the main
// thread, runs there for as long as nclipd does.
type daemon struct {
	home    string
	store   *store.Store
	desk    *platform.Desk
	seen    echo
	paused  atomic.Bool
	fonts   chan struct{} // closed when the fonts are read
	unread  chan struct{} // gets a token when a picture was stored: its text is to be read
	waiting atomic.Bool   // pictures wait for something that reads them

	mu      sync.Mutex // guards what follows
	model   *popup.Model
	ui      *ui.UI
	theme   *ui.Theme
	window  *gio.Window     // the popup's window, once the popup was called
	up      bool            // that window is on the screen, or on its way there
	at      image.Rectangle // where it was last asked to be, this use
	shown   bool            // the popup is up, or coming up
	uses    int             // counts the popup's uses
	view    uintptr         // that window's view, by which the desk places it; 0 until it is there
	inFront bool            // nclipd was in front, this use
	pasting bool            // an entry is on its way into the window the popup was called from
	reads   map[int64]asked // the pictures that are being read for Shift+Enter
	waits   int             // counts the times Shift+Enter waited for a translation: the last of them pastes
	target  int             // the program the popup was called from: where Enter pastes
	lost    time.Time       // when the popup went away because another window came to the front
	asked   time.Time       // when the popup was asked for, to say how long its window took
	place   popup.Place     // what state.json remembers of the panel's window on Windows; kept as it is

	// Where the popup is, and what the screen leaves to programs, in the
	// screen's own points, counted from its upper left; nothing until the
	// desk said so.
	rect, work image.Rectangle
	left       bool // the panel goes to the left of the popup, where there is more room
	wide       int  // how wide the panel wants to be, in points; 0 for no panel
}

func run(home string, s *store.Store) error {
	cfg := app.LoadConfig(home)
	state := app.LoadState(home)
	d := &daemon{home: home, store: s, fonts: make(chan struct{})}
	if self, err := os.Executable(); err == nil {
		askedOnce = askedFor(self)
	}
	d.place = popup.Place{Moved: state.Preview.Moved, Offset: image.Pt(state.Preview.DX, state.Preview.DY),
		Size: image.Pt(state.Preview.Width, state.Preview.Height)}
	// The pictures that are in the history already are read first.
	d.unread = make(chan struct{}, 1)
	d.unread <- struct{}{}
	d.desk = &platform.Desk{MaxText: store.MaxText, Copied: d.copied, Open: d.toggle, Menu: d.menu,
		Trouble: func(what string) { log.Print(what) }, Front: d.front, Placed: d.placed}
	d.model = &popup.Model{Store: s, Now: time.Now, Columns: state.View == "columns", Persona: state.Persona, Active: cfg.Active, Pair: state.Translate, Last: cmp.Or(state.TranslateLast, state.Translate)}
	d.model.Arrived = func() { d.redraw() }
	d.model.Setup = &popup.Setup{
		Config:       func() app.Config { return app.LoadConfig(home) },
		Save:         d.configure,
		Autostart:    platform.Autostart,
		SetAutostart: platform.SetAutostart,
		SetTyping:    d.setTyping,
		Words: func() ([]string, error) {
			key, err := app.Key(home)
			if err != nil {
				return nil, err
			}
			return bip39.Encode(key)
		},
		Show:     d.show,
		Pictures: s.Pictures(),
		File:     app.ConfigFile(home),
	}
	d.theme = &ui.Theme{}
	d.ui = ui.New(d.model, d.theme)
	d.ui.Paste, d.ui.Hide, d.ui.Remember, d.ui.Paused = d.paste, d.gone, d.remember, d.paused.Load
	d.ui.Fixed = true
	d.ui.Invalidate = func() {
		d.mu.Lock()
		d.again()
		d.mu.Unlock()
	}
	// Reading the computer's fonts takes a moment; it is done by the time
	// the popup is first asked for.
	go func() {
		d.theme.Shaper = ui.NewShaper()
		close(d.fonts)
	}()
	go d.reader()
	if hotkey, err := platform.ParseHotkey(cfg.Hotkey); err != nil {
		log.Print("no hotkey: ", err)
	} else {
		d.desk.Hotkey = hotkey
	}
	d.setTray()
	// The application is the main thread's, and stays there; the desk runs
	// beside it, and when it is done, so is nclipd.
	go func() {
		err := d.desk.Run()
		s.Close()
		if err != nil {
			log.Fatal("nclipd stops: ", err)
		}
		log.Print("nclipd was quit")
		os.Exit(0)
	}()
	gio.Main()
	return nil
}

// background has a run of this program get the processor only when nothing
// else wants it.
func background(run *exec.Cmd) {
	run.Path, run.Args = "/usr/bin/nice", append([]string{"nice", "-n", "19"}, run.Args...)
}

// What would be said where nothing reads the text in pictures. On a Mac
// something always does: Vision is part of macOS.
const (
	noReaderNote  = "Nothing on this Mac reads the text in pictures."
	noReaderTitle = "nclip keeps your pictures private"
	noReaderText  = "Nothing on this Mac reads the text in pictures, so nclip gives no picture to AIs."
)

// configure is the settings page saving a changed configuration; d.mu is
// held. The file is written, and the watcher goes by it at once: the icon
// names the default persona, and another hotkey opens the popup. A hotkey
// that can't be one changes nothing. One that macOS does not take is taken
// back: the one before stays, in the file too, and the page says so.
func (d *daemon) configure(c app.Config) error {
	before := app.LoadConfig(d.home)
	hotkey, err := platform.ParseHotkey(c.Hotkey)
	if err != nil {
		return err
	}
	c.Hotkey = platform.HotkeyName(hotkey) // however it was typed
	if err := app.SaveConfig(d.home, c); err != nil {
		return err
	}
	d.theme.SetDark(app.LoadConfig(d.home).Dark(d.desk.DarkMode()))
	d.setTray()
	if c.Hotkey != before.Hotkey {
		d.desk.SetHotkey(hotkey, func(err error) {
			if err == nil {
				return
			}
			d.mu.Lock()
			now := app.LoadConfig(d.home)
			now.Hotkey = before.Hotkey
			if err := app.SaveConfig(d.home, now); err != nil {
				log.Print("the hotkey was not set back in config.json: ", err)
			}
			if was, err := platform.ParseHotkey(before.Hotkey); err == nil {
				d.desk.SetHotkey(was, func(error) {})
			}
			d.model.SettingsChanged(c.Hotkey + " can't be the hotkey: " + err.Error() + ". It is still " + before.Hotkey + ".")
			d.mu.Unlock()
			d.redraw()
		})
	}
	return nil
}

// setTyping is the settings page's row for what Enter does: it types Cmd+V
// into the program, or only copies. Switched on again, the next Enter has
// macOS ask once more, if nclipd is not let to type by then. d.mu is held.
func (d *daemon) setTyping(on bool) error {
	c := app.LoadConfig(d.home)
	c.Paste = "copy"
	if on {
		c.Paste = ""
	}
	if err := app.SaveConfig(d.home, c); err != nil {
		return err
	}
	state := app.LoadState(d.home)
	state.Typing = ""
	return app.SaveState(d.home, state)
}

// askedOnce is what state.json holds once macOS was had to ask whether
// nclipd may type: it is asked once. macOS knows a program that was built
// on the Mac it runs on by its very bytes, and its yes is for those: other
// bytes, be they of the same version, are a program it never let type, and
// is asked for once again. So what is remembered goes by the bytes too.
var askedOnce = "asked for " + app.Version

// askedFor is that note for the nclipd in a file: the start of its bytes'
// SHA-256. A file that can't be read is known by nclip's version.
func askedFor(nclipd string) string {
	f, err := os.Open(nclipd)
	if err != nil {
		return "asked for " + app.Version
	}
	defer f.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, f); err != nil {
		return "asked for " + app.Version
	}
	return "asked for " + hex.EncodeToString(sum.Sum(nil)[:8])
}

// ask has macOS show its question, if it was not shown for this nclipd
// before.
func (d *daemon) ask() {
	d.mu.Lock() // the popup saves into the same file
	state := app.LoadState(d.home)
	first := state.Typing != askedOnce
	if first {
		state.Typing = askedOnce
		if err := app.SaveState(d.home, state); err != nil {
			log.Print("that macOS was asked for the leave to type was not remembered: ", err)
		}
	}
	d.mu.Unlock()
	if first {
		d.desk.Ask()
	}
}

// again asks the popup's window for a frame; d.mu is held.
func (d *daemon) again() {
	if d.window != nil {
		d.window.Invalidate()
	}
}

// gone notes that the popup is no longer up, which takes its window off
// the screen with its next frame, and gives back the memory its pictures
// and texts took; d.mu is held. It is also what the popup calls for Esc on the list.
func (d *daemon) gone() {
	d.shown = false
	d.ui.Release()
	d.again()
	go func() {
		time.Sleep(2 * time.Second)
		debug.FreeOSMemory()
	}()
}

// call is toggle, and with settings it is Settings in the tray icon's menu:
// the popup comes up with its settings page, or shows it if it is up.
func (d *daemon) call(settings bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.shown && settings {
		d.model.Escape() // out of the tag line or the help, if it is there
		d.model.Command('S')
		d.again()
		return
	}
	if d.shown {
		d.gone()
		return
	}
	// A click on the icon in the menu bar takes the keyboard from the popup
	// first, which closes it; that click is not to open it again. And while an
	// entry is on its way into its window, the popup stays away: it would
	// come between the two.
	if !settings && time.Since(d.lost) < 300*time.Millisecond || d.pasting {
		return
	}
	if d.waiting.Load() {
		// Pictures wait for something to read them: this is a moment to see
		// whether it is there now.
		select {
		case d.unread <- struct{}{}:
		default:
		}
	}
	cfg := app.LoadConfig(d.home)
	d.theme.SetDark(cfg.Dark(d.desk.DarkMode()))
	d.model.Active = cfg.Active
	d.model.Translator, d.model.Beside = nutsTranslator(), cfg.Translation == app.SideBySide
	d.model.Open(cfg.Personas)
	d.ui.Opened()
	if settings {
		d.model.Command('S')
	}
	d.target, d.shown, d.inFront = d.desk.Target(), true, false
	d.uses++
	d.rect, d.work, d.wide, d.at = image.Rectangle{}, image.Rectangle{}, 0, image.Rectangle{}
	d.ui.PanelMax = image.Point{}
	d.asked = time.Now()
	if d.window == nil {
		// The first time: the window is made, and put in its place when it
		// is there.
		d.window = new(gio.Window)
		d.window.Option(gio.Title("nclip"), gio.Decorated(false), gio.Size(unit.Dp(size.X), unit.Dp(size.Y)))
		go d.loop(d.window)
		return
	}
	if d.view != 0 {
		d.up = true
		d.desk.Place(d.view, size)
	}
}

// size is how large the popup is, in a screen's points.
var size = image.Pt(960, 678)

// front is macOS saying that another program is in front now. Once nclipd
// was, any other means that the person went on to something else: the popup
// goes, as it does when its window loses the keyboard.
func (d *daemon) front(own bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case own:
		d.inFront = d.shown
	case d.shown && d.inFront:
		d.gone()
		d.lost = time.Now()
	}
}

// placed is the desk saying where it put the popup's window.
func (d *daemon) placed(view uintptr, popup, work image.Rectangle) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.shown || d.view != view || popup.Empty() {
		return
	}
	d.rect, d.work = popup, work
	d.left = popup.Min.X-work.Min.X > work.Max.X-popup.Max.X
	d.again()
}

// send has the entries pasted that paste worked out: the popup goes, the
// program it was called from comes back to the front, and they are typed
// into it. d.mu is held, in a frame.
func (d *daemon) send(clips []platform.Clip, form popup.Form) {
	target := d.target
	d.pasting = true
	d.gone()
	go d.put(clips, target)
}

// What the quiet notification says when an entry is on the clipboard and
// nclip did not type Ctrl+V.
const (
	copiedTitle = "nclip copied it"
	copiedText  = "Press Cmd+V to paste."
)

// put puts one thing after the other on the clipboard and types Cmd+V for
// each into the program the popup was called from, and into no other. Most
// often it is one.
//
// Typing takes the leave of macOS, which nclipd is given under Privacy &
// Security, Accessibility; the first time it has none, macOS is had to ask,
// with its own dialog. Without that leave, or where the settings say that
// Enter only copies, or the program did not come back to the front, or the
// popup was called from none, or a key is still held down, the first of
// them is on the clipboard and a quiet note says so: Cmd+V pastes it.
func (d *daemon) put(clips []platform.Clip, target int) {
	defer func() {
		d.mu.Lock()
		d.pasting = false
		d.mu.Unlock()
	}()
	typed := app.LoadConfig(d.home).Paste != "copy"
	for i, clip := range clips {
		if i > 0 {
			time.Sleep(between)
		}
		mark, sequence, err := d.desk.SetClipboard(clip)
		if err != nil {
			log.Print("pasting: ", err)
			return
		}
		if !typed {
			d.copiedOnly(len(clips))
			return
		}
		if err = d.desk.PasteInto(target, sequence, mark); err != nil {
			log.Print("pasting: ", err)
			if i == 0 {
				d.copiedOnly(len(clips))
			}
			if errors.Is(err, platform.ErrRefused) {
				d.ask()
			}
			return
		}
	}
}

// copiedOnly says that the entry is on the clipboard, for Cmd+V.
func (d *daemon) copiedOnly(of int) {
	text := copiedText
	if of > 1 {
		text = fmt.Sprintf("The first of %d pastes is on the clipboard: press Cmd+V.", of)
	}
	d.desk.Hint(copiedTitle, text)
}

// loop takes the events of the popup's window and draws it.
func (d *daemon) loop(w *gio.Window) {
	<-d.fonts
	var ops op.Ops
	focused := false
	for {
		switch e := w.Event().(type) {
		case gio.AppKitViewEvent:
			// The window is there: the desk puts it at the pointer.
			if !e.Valid() {
				break
			}
			d.mu.Lock()
			first := d.view == 0
			d.view = e.View
			place := first && d.shown
			if place {
				d.up = true
			}
			d.mu.Unlock()
			if place {
				d.desk.Place(e.View, size)
			} else if first {
				d.desk.Away(e.View) // the popup went before its window was there
			}
		case gio.ConfigEvent:
			// Another window was clicked, or came up: the popup goes.
			d.mu.Lock()
			if focused && !e.Config.Focused && d.shown {
				d.gone()
				d.lost = time.Now()
			}
			focused = e.Config.Focused
			d.mu.Unlock()
		case gio.FrameEvent:
			gtx := gio.NewContext(&ops, e)
			d.mu.Lock()
			if d.shown {
				d.frame(gtx)
			} else {
				d.ui.Blank(gtx)
			}
			asked := d.asked
			if d.shown && !d.rect.Empty() {
				d.asked = time.Time{}
			} else {
				asked = time.Time{}
			}
			// The popup went, by a key of this frame or before it: its
			// window goes off the screen.
			view, away := d.view, !d.shown && d.up
			if away {
				d.up = false
			}
			var to image.Rectangle
			if want := d.wanted(); d.shown && !want.Empty() && want != d.at {
				d.at, to = want, want
			}
			d.mu.Unlock()
			e.Frame(gtx.Ops)
			if !asked.IsZero() {
				log.Printf("the popup was up in %d ms", time.Since(asked).Milliseconds())
			}
			switch {
			case away:
				d.desk.Away(view)
			case !to.Empty():
				d.desk.Move(view, to)
			}
		case gio.DestroyEvent:
			// macOS took the window away, which nothing here asks for. The
			// next call makes another. This was the window's last event:
			// asking it for one more would have the window library make a
			// window of its own.
			log.Print("the popup's window is gone: ", e.Err)
			d.mu.Lock()
			if d.window == w {
				d.window, d.view, d.up = nil, 0, false
				if d.shown {
					d.gone()
				}
			}
			d.mu.Unlock()
			return
		}
	}
}

// wanted is where the popup's window is to be, once the desk has said where
// the popup is: there, and with a panel as much more to its side as the
// panel is wide, and a line between the two. d.mu is held.
func (d *daemon) wanted() image.Rectangle {
	r := d.rect
	switch {
	case r.Empty() || d.wide == 0:
	case d.left:
		r.Min.X -= d.wide + 1
	default:
		r.Max.X += d.wide + 1
	}
	return r
}

// frame draws the window and takes its keys; d.mu is held. What it draws
// goes by how large the window is, not by how large it was asked to be:
// while the window is as wide as the popup, it is all popup, and once it is
// wider, what is more is the panel's, on the side the window grew to. So
// the list never moves on the screen.
func (d *daemon) frame(gtx layout.Context) {
	size := gtx.Constraints.Max
	one := 1 // how many of the window's pixels are one of the screen's points
	list, panel := size.X, 0
	if !d.rect.Empty() {
		one = max(1, (size.Y+d.rect.Dy()/2)/d.rect.Dy())
		if w := d.rect.Dx() * one; size.X > w+one {
			list, panel = w, size.X-w-one
		}
	}
	at, beside, line := 0, list+one, list
	if d.left && panel > 0 {
		at, beside, line = panel+one, 0, panel
	}
	pane := func(x, width int, draw func(layout.Context) layout.Dimensions) {
		defer op.Offset(image.Pt(x, 0)).Push(gtx.Ops).Pop()
		defer clip.Rect{Max: image.Pt(width, size.Y)}.Push(gtx.Ops).Pop()
		gtx := gtx
		gtx.Constraints = layout.Exact(image.Pt(width, size.Y))
		draw(gtx)
	}
	pane(at, list, d.ui.Layout)
	if !d.shown {
		return // Esc, or Enter
	}
	up := d.model.Panel() && !d.rect.Empty()
	if up {
		room := d.work.Max.X - d.rect.Max.X
		if d.left {
			room = d.rect.Min.X - d.work.Min.X
		}
		d.ui.PanelMax = image.Pt(max(1, (room-1)*one), size.Y)
	}
	switch {
	case up && panel > 0:
		pane(beside, panel, d.ui.LayoutPanel)
	case up:
		// The window is not wide enough yet. The panel is laid out to say
		// how wide it wants to be, and what that drew is left out.
		measure := op.Record(gtx.Ops)
		gtx := gtx
		gtx.Constraints = layout.Exact(d.ui.PanelMax)
		d.ui.LayoutPanel(gtx)
		measure.Stop()
	case panel > 0:
		pane(beside, panel, d.ui.Blank)
	}
	if panel > 0 {
		paint.FillShape(gtx.Ops, d.theme.Pal.Line, clip.Rect{Min: image.Pt(line, 0), Max: image.Pt(line+one, size.Y)}.Op())
	}
	switch want := d.ui.PanelWant.X; {
	case !up:
		d.wide = 0
	case want > 0:
		d.wide = (want + one - 1) / one
	}
}
