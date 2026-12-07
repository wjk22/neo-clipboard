//go:build linux && cgo

package main

import (
	"cmp"
	"errors"
	"fmt"
	"image"
	"log"
	"os/exec"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	gio "gioui.org/app"
	"gioui.org/io/key"
	"gioui.org/io/system"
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

// daemon is nclipd at work on KDE Plasma: the desk that hears copies, the
// hotkey and the tray icon, and the popup.
//
// A program on Wayland can't hide a window of its own, put it anywhere, or
// take the keyboard. So the popup's window is made anew every time it is
// called, which is when the desktop gives a window the keyboard, and closed
// when it goes. KWin puts it where the mouse pointer is, by the script the
// desk gave it, and tells where that is. And the panel is no window beside
// the popup's but the other half of the same one: the window is made wider
// by what the panel wants, to the side that has more room, and narrow again
// when the panel goes. It asks KWin for that in the one way a window can
// ask a script anything: its title carries the place it wants.
//
// The desk's calls come from goroutines of their own, and the window's
// events are taken in loop. What is done to a window is done there: Gio's
// windows on Wayland are not for several goroutines, except to be asked for
// a frame.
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
	window  *gio.Window     // the popup's window while it is up
	shown   bool            // the popup is up, or coming up
	uses    int             // counts the popup's uses
	inFront bool            // KWin said that the popup's window is in front, this use
	pasting bool            // an entry is on its way into the window the popup was called from
	reads   map[int64]asked // the pictures that are being read for Shift+Enter
	waits   int             // counts the times Shift+Enter waited for a translation: the last of them pastes
	target  string          // the window the popup was called from: where Enter pastes
	lost    time.Time       // when the popup went away because another window came to the front
	asked   time.Time       // when the popup was asked for, to say how long its window took
	place   popup.Place     // what state.json remembers of the panel's window on Windows; kept as it is

	// Where KWin put the popup, and what the screen leaves to programs, in
	// KWin's pixels, which are those of a screen without scaling; nothing
	// until it said so.
	rect, work image.Rectangle
	ratio      float64         // that screen's scaling
	left       bool            // the panel goes to the left of the popup, where there is more room
	wide       int             // how wide the panel wants to be, in KWin's pixels; 0 for no panel
	held       key.Modifiers   // Shift, Ctrl and the like, as far as they are held down
	out        []platform.Clip // what is pasted once those keys are let go
	until      time.Time       // how long that is waited for
}

func run(home string, s *store.Store) error {
	gio.ID = platform.AppID // by this name KWin and the portals know the window's program
	cfg := app.LoadConfig(home)
	state := app.LoadState(home)
	d := &daemon{home: home, store: s, fonts: make(chan struct{})}
	d.place = popup.Place{Moved: state.Preview.Moved, Offset: image.Pt(state.Preview.DX, state.Preview.DY),
		Size: image.Pt(state.Preview.Width, state.Preview.Height)}
	// The pictures that are in the history already are read first.
	d.unread = make(chan struct{}, 1)
	d.unread <- struct{}{}
	d.desk = &platform.Desk{MaxText: store.MaxText, Copied: d.copied, Open: d.toggle, Menu: d.menu,
		Trouble: func(what string) { log.Print(what) }, Front: d.front, Placed: d.placed, Token: state.Typing, Keep: d.keep}
	d.model = &popup.Model{Store: s, Now: time.Now, Columns: state.View == "columns", Persona: state.Persona, Active: cfg.Active, Pair: state.Translate, Last: cmp.Or(state.TranslateLast, state.Translate)}
	d.model.Arrived = func() { d.redraw() }
	d.model.Setup = &popup.Setup{
		Config:       func() app.Config { return app.LoadConfig(home) },
		Save:         d.configure,
		Autostart:    platform.Autostart,
		SetAutostart: platform.SetAutostart,
		Hotkey:       d.desk.Keys,
		ChangeHotkey: d.desk.ChangeHotkey,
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
	return d.desk.Run()
}

// background has a run of this program get the processor only when nothing
// else wants it, and what it starts, Tesseract, with it.
func background(run *exec.Cmd) {
	if nice, err := exec.LookPath("nice"); err == nil {
		run.Path, run.Args = nice, append([]string{"nice", "-n", "19"}, run.Args...)
	}
}

// What the last row says where a picture's text was asked for and nothing
// here reads one.
const noReaderNote = "Tesseract, which reads the text in pictures, is not installed."

// What the user is told, once, where nothing reads the text in pictures.
const (
	noReaderTitle = "nclip keeps your pictures private"
	noReaderText  = "Tesseract, which reads the text in pictures, is not installed, so nclip gives no picture to AIs. " +
		"With tesseract-ocr and a language installed, they are read."
)

// configure is the settings page saving a changed configuration; d.mu is
// held. The file is written, and the watcher goes by it at once: the tray
// icon names the default persona. The hotkey is not among what is saved
// here: it is the desktop's, and changed in the desktop's own settings.
func (d *daemon) configure(c app.Config) error {
	if _, err := platform.ParseHotkey(c.Hotkey); err != nil {
		return err
	}
	if err := app.SaveConfig(d.home, c); err != nil {
		return err
	}
	d.theme.SetDark(app.LoadConfig(d.home).Dark(d.desk.DarkMode()))
	d.setTray()
	return nil
}

// setTyping is the settings page's row for what Enter does: it types
// Ctrl+V into the window, or only copies. Either way the leave the desktop
// gave is given up: switched on again, Enter asks for it anew. d.mu is held.
func (d *daemon) setTyping(on bool) error {
	c := app.LoadConfig(d.home)
	c.Paste = "copy"
	if on {
		c.Paste = ""
	}
	if err := app.SaveConfig(d.home, c); err != nil {
		return err
	}
	d.desk.Forget()
	state := app.LoadState(d.home)
	state.Typing = ""
	return app.SaveState(d.home, state)
}

// keep remembers the leave to type the desktop gave, for the next start.
func (d *daemon) keep(token string) {
	d.mu.Lock() // the popup saves into the same file
	defer d.mu.Unlock()
	state := app.LoadState(d.home)
	state.Typing = token
	if err := app.SaveState(d.home, state); err != nil {
		log.Print("the desktop's leave to type was not remembered: ", err)
	}
}

// again asks the popup's window for a frame; d.mu is held, and so the
// window is not one that is being closed.
func (d *daemon) again() {
	if d.window != nil {
		d.window.Invalidate()
	}
}

// gone notes that the popup is no longer up, which closes its window with
// its next frame, and gives back the memory its pictures and texts took;
// d.mu is held. It is also what the popup calls for Esc on the list.
func (d *daemon) gone() {
	if d.out != nil {
		d.out, d.pasting = nil, false // what waited for a key to be let go is not pasted
	}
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
	// A click on the tray icon may take the keyboard from the popup first,
	// which closes it; that click is not to open it again. And while an
	// entry is on its way into its window, the popup stays away: it would
	// come between the two.
	if !settings && time.Since(d.lost) < 300*time.Millisecond || d.pasting {
		return
	}
	if d.waiting.Load() {
		// Pictures wait for Tesseract: this is a moment to see whether it
		// is there now.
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
	d.rect, d.work, d.wide, d.held, d.out = image.Rectangle{}, image.Rectangle{}, 0, 0, nil
	d.ui.PanelMax = image.Point{}
	w := new(gio.Window)
	w.Option(gio.Title("nclip"), gio.Decorated(false), gio.Size(unit.Dp(960), unit.Dp(678)))
	d.window, d.asked = w, time.Now()
	go d.loop(w)
}

// front is KWin saying which window is in front now. Once the popup's was,
// any other means that the person went on to something else: the popup
// goes, as it does when it loses the keyboard.
func (d *daemon) front(w platform.Window) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case w.Kind == "nclip":
		d.inFront = d.shown
	case d.shown && d.inFront:
		d.gone()
		d.lost = time.Now()
	}
}

// placed is KWin saying where it put the popup's window.
func (d *daemon) placed(popup, work image.Rectangle, ratio float64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.shown || popup.Empty() {
		return
	}
	d.rect, d.work, d.ratio = popup, work, ratio
	d.left = popup.Min.X-work.Min.X > work.Max.X-popup.Max.X
	d.again()
}

// send has the entries pasted that paste worked out, once no key is held
// down that would make something else of the Ctrl+V nclip types: Shift is,
// right after Shift+Enter. The window stays for that moment, since only a
// window is told of keys. d.mu is held, in a frame, and that frame goes on
// with it.
func (d *daemon) send(clips []platform.Clip, form popup.Form) {
	switch form {
	case popup.PlainText:
		d.held |= key.ModShift
	case popup.OneLine:
		d.held |= key.ModCtrl
	}
	d.out, d.until, d.pasting = clips, time.Now().Add(700*time.Millisecond), true
}

// modifiers are the keys that are held for another.
var modifiers = map[key.Name]key.Modifiers{
	key.NameShift: key.ModShift, key.NameCtrl: key.ModCtrl, key.NameAlt: key.ModAlt, key.NameSuper: key.ModSuper,
}

// keys notes which of those keys went down and which were let go, and
// starts the paste that waited for them; d.mu is held, in a frame.
func (d *daemon) keys(gtx layout.Context) {
	const any = key.ModShift | key.ModCtrl | key.ModAlt | key.ModSuper
	for {
		e, ok := gtx.Event(key.Filter{Name: key.NameShift, Optional: any}, key.Filter{Name: key.NameCtrl, Optional: any},
			key.Filter{Name: key.NameAlt, Optional: any}, key.Filter{Name: key.NameSuper, Optional: any})
		if !ok {
			break
		}
		if k, ok := e.(key.Event); ok && k.State == key.Press {
			d.held |= modifiers[k.Name]
		} else if ok {
			d.held &^= modifiers[k.Name]
		}
	}
	if d.out == nil {
		return
	}
	clips, target, typed := d.out, d.target, d.held == 0
	if !typed && time.Now().Before(d.until) {
		gtx.Execute(op.InvalidateCmd{At: d.until})
		return
	}
	d.out = nil
	d.gone()
	go d.put(clips, target, typed)
}

// What the quiet notification says when an entry is on the clipboard and
// nclip did not type Ctrl+V.
const (
	copiedTitle = "nclip copied it"
	copiedText  = "Press Ctrl+V to paste."
)

// put puts one thing after the other on the clipboard and types Ctrl+V for
// each into the window the popup was called from, and into no other. Most
// often it is one.
//
// Typing takes the desktop's leave, which it asks the person for the first
// time. Where that was refused, or the settings say that Enter only copies,
// or the window did not come back to the front, or nclip can't tell which
// window is in front, or a key is still held down, the first of them is on
// the clipboard and a quiet notification says so: Ctrl+V pastes it.
func (d *daemon) put(clips []platform.Clip, target string, typed bool) {
	defer func() {
		d.mu.Lock()
		d.pasting = false
		d.mu.Unlock()
	}()
	typed = typed && app.LoadConfig(d.home).Paste != "copy"
	for i, clip := range clips {
		if i > 0 {
			time.Sleep(between)
		}
		mark, err := d.desk.SetClipboard(clip)
		if err != nil {
			log.Print("pasting: ", err)
			return
		}
		if !typed {
			d.copiedOnly(len(clips))
			return
		}
		err = d.desk.PasteInto(target, d.desk.ClipboardSequence(), mark)
		if errors.Is(err, platform.ErrRefused) {
			// A no is kept: Enter copies from now on, and the settings
			// page has the row that changes it.
			d.mu.Lock()
			c := app.LoadConfig(d.home)
			c.Paste = "copy"
			if err := app.SaveConfig(d.home, c); err != nil {
				log.Print("that Enter only copies was not written to config.json: ", err)
			}
			d.mu.Unlock()
			log.Print("pasting: the desktop was told not to let nclip type; Enter copies from now on")
		} else if err != nil {
			log.Print("pasting: ", err)
		}
		if err != nil {
			if i == 0 {
				d.copiedOnly(len(clips))
			}
			return
		}
	}
}

// copiedOnly says that the entry is on the clipboard, for Ctrl+V.
func (d *daemon) copiedOnly(of int) {
	text := copiedText
	if of > 1 {
		text = fmt.Sprintf("The first of %d pastes is on the clipboard: press Ctrl+V.", of)
	}
	d.desk.Hint(copiedTitle, text)
}

// loop takes the events of one window of the popup and draws it, until the
// window is closed.
func (d *daemon) loop(w *gio.Window) {
	<-d.fonts
	var ops op.Ops
	focused, closing, title := false, false, "nclip"
	for {
		switch e := w.Event().(type) {
		case gio.ConfigEvent:
			// Another window was clicked, or came up: the popup goes.
			d.mu.Lock()
			if focused && !e.Config.Focused && d.window == w && d.shown {
				d.gone()
				d.lost = time.Now()
			}
			focused = e.Config.Focused
			d.mu.Unlock()
		case gio.FrameEvent:
			gtx := gio.NewContext(&ops, e)
			d.mu.Lock()
			want := title
			if d.window == w && d.shown {
				d.frame(d.scaled(gtx))
				want = d.title()
			} else {
				d.ui.Blank(gtx)
			}
			asked := d.asked
			d.asked = time.Time{}
			// The popup went, by a key of this frame or before it: the
			// window is closed, and nobody asks it for a frame from here on.
			leave := !closing && !(d.window == w && d.shown)
			if leave && d.window == w {
				d.window = nil
			}
			d.mu.Unlock()
			e.Frame(gtx.Ops)
			if !asked.IsZero() {
				log.Printf("the popup's window was made in %d ms", time.Since(asked).Milliseconds())
			}
			switch {
			case leave:
				closing = true
				w.Perform(system.ActionClose)
			case !closing && want != title:
				title = want
				w.Option(gio.Title(title))
			}
		case gio.DestroyEvent:
			// Closed, by nclipd or as with Alt+F4.
			d.mu.Lock()
			if d.window == w {
				d.window = nil
				if d.shown {
					d.gone()
				}
			}
			d.mu.Unlock()
			return
		}
	}
}

// scaled is a frame drawn no larger than on a screen scaled to 125 %: on
// one scaled further, KWin's script made the window as much smaller.
func (d *daemon) scaled(gtx layout.Context) layout.Context {
	if most := float64(platform.MostDPI) / 96; d.ratio > most {
		gtx.Metric.PxPerDp *= float32(most / d.ratio)
		gtx.Metric.PxPerSp *= float32(most / d.ratio)
	}
	return gtx
}

// title is the title the popup's window has: the place it wants, for KWin's
// script to read, once KWin has said where the popup is. That is the
// popup's place, and with a panel as much more to its side as the panel is
// wide, and a line between the two. d.mu is held.
func (d *daemon) title() string {
	if d.rect.Empty() {
		return "nclip"
	}
	r := d.rect
	switch {
	case d.wide == 0:
	case d.left:
		r.Min.X -= d.wide + 1
	default:
		r.Max.X += d.wide + 1
	}
	return fmt.Sprintf("nclip %d,%d,%d,%d", r.Min.X, r.Min.Y, r.Dx(), r.Dy())
}

// frame draws the window and takes its keys; d.mu is held. What it draws
// goes by how large the window is, not by how large it was asked to be:
// while the window is as wide as the popup, it is all popup, and once KWin
// made it wider, what is more is the panel's, on the side the window grew
// to. So the list never moves on the screen.
func (d *daemon) frame(gtx layout.Context) {
	size := gtx.Constraints.Max
	one := 1 // how many of the window's pixels are one of KWin's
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
	d.keys(gtx)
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
	// A window without a title bar has no edge of its own on KDE: a hairline
	// around it tells it from a window of the same colour behind it.
	for _, edge := range []image.Rectangle{
		{Max: image.Pt(size.X, one)}, {Min: image.Pt(0, size.Y-one), Max: size},
		{Max: image.Pt(one, size.Y)}, {Min: image.Pt(size.X-one, 0), Max: size},
	} {
		paint.FillShape(gtx.Ops, d.theme.Pal.Line, clip.Rect(edge).Op())
	}
	switch want := d.ui.PanelWant.X; {
	case !up:
		d.wide = 0
	case want > 0:
		d.wide = (want + one - 1) / one
	}
}
