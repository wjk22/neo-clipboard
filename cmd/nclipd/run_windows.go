package main

import (
	"cmp"
	"image"
	"log"
	"os/exec"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	gio "gioui.org/app"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/bip39"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
	"github.com/wjk22/neo-clipboard/internal/ui"
)

// daemon is nclipd at work: the desk that hears copies, the hotkey and the
// tray icon, and the popup.
//
// Several threads meet here. The desk's calls copied, toggle and menu. The
// popup's window has its own, which belongs to Gio, and so has the
// panel's, which shows the preview or the details beside it. And loop and
// besideLoop, between them, take the two windows' events and draw. Whatever
// asks something of a window from its loop does so in a goroutine of its
// own: the window answers only once its loop is back waiting for its next
// event. Placing the panel's window is such a thing; what is done to that
// window goes one after the other, in moves.
type daemon struct {
	home    string
	store   *store.Store
	desk    *platform.Desk
	seen    echo
	paused  atomic.Bool
	fonts   chan struct{} // closed when the fonts are read
	unread  chan struct{} // gets a token when a picture was stored: its text is to be read
	waiting atomic.Bool   // pictures wait for Windows to have a language to read them in
	drawn   chan struct{} // gets a token with every frame drawn

	mu      sync.Mutex // guards what follows
	model   *popup.Model
	ui      *ui.UI
	theme   *ui.Theme
	window  *gio.Window     // nil until the popup is first asked for
	hwnd    uintptr         // the window's handle; 0 while it is being made
	shown   bool            // the popup is up, or coming up
	uses    int             // counts the popup's uses; what was asked of the window for an earlier one is dropped
	focused bool            // the popup has the keyboard
	pasting bool            // an entry is on its way into the window the popup was called from
	reads   map[int64]asked // the pictures that are being read for Shift+Enter
	waits   int             // counts the times Shift+Enter waited for a translation: the last of them pastes
	target  uintptr         // the window the popup was called from: where Enter pastes
	lost    time.Time       // when the popup went away because another window was clicked
	asked   time.Time       // when the popup was first asked for, to say how long its window took

	// The panel's window, beside the popup's: as large as what it shows.
	at       image.Point     // where the mouse pointer was when the popup was called
	on       platform.Screen // the screen the pointer was on: the popup's
	beside   *gio.Window     // the panel's window; nil until the panel is first asked for
	bhwnd    uintptr         // its handle; 0 while it is being made
	bfocused bool            // it has the keyboard: it was just made, or is clicked or moved
	place    popup.Place     // what is remembered of it: where it was moved and how large it was made
	list     image.Rectangle // where the popup was when the panel was put beside it
	placed   image.Rectangle // where the panel's window was put last; empty while it is not shown
	want     image.Point     // the size the panel asked for then
	carried  bool            // its window was brought to the screen it is to show on, to measure there
	moves    line
}

// line runs what it is given, one after the other, in a goroutine of its own.
type line struct {
	mu   sync.Mutex
	jobs []func()
	wake chan struct{}
}

func (l *line) do(job func()) {
	l.mu.Lock()
	l.jobs = append(l.jobs, job)
	l.mu.Unlock()
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *line) run() {
	for range l.wake {
		for {
			l.mu.Lock()
			if len(l.jobs) == 0 {
				l.mu.Unlock()
				break
			}
			job := l.jobs[0]
			l.jobs = l.jobs[1:]
			l.mu.Unlock()
			job()
		}
	}
}

// gone notes that the popup is no longer up, and gives back the memory its
// pictures and texts took; d.mu is held.
func (d *daemon) gone() {
	d.shown = false
	d.away()
	d.ui.Release()
	go func() {
		time.Sleep(2 * time.Second)
		debug.FreeOSMemory()
	}()
}

func run(home string, s *store.Store) error {
	cfg := app.LoadConfig(home)
	state := app.LoadState(home)
	d := &daemon{home: home, store: s, fonts: make(chan struct{}), drawn: make(chan struct{}, 1)}
	d.place = popup.Place{Moved: state.Preview.Moved, Offset: image.Pt(state.Preview.DX, state.Preview.DY),
		Size: image.Pt(state.Preview.Width, state.Preview.Height)}
	// The pictures that are in the history already are read first.
	d.unread = make(chan struct{}, 1)
	d.unread <- struct{}{}
	d.moves.wake = make(chan struct{}, 1)
	go d.moves.run()
	d.model = &popup.Model{Store: s, Now: time.Now, Columns: state.View == "columns", Persona: state.Persona, Active: cfg.Active, Pair: state.Translate, Last: cmp.Or(state.TranslateLast, state.Translate)}
	d.model.Arrived = func() { d.redraw() }
	d.model.Setup = &popup.Setup{
		Config:       func() app.Config { return app.LoadConfig(home) },
		Save:         d.configure,
		Autostart:    platform.Autostart,
		SetAutostart: platform.SetAutostart,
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
	d.theme.SetDark(app.LoadConfig(home).Dark(platform.DarkMode()))
	d.ui = ui.New(d.model, d.theme)
	d.ui.Paste, d.ui.Hide, d.ui.Remember, d.ui.Paused = d.paste, d.escape, d.remember, d.paused.Load
	d.ui.Invalidate = func() {
		d.mu.Lock()
		w, beside := d.window, d.beside
		d.mu.Unlock()
		if w != nil {
			w.Invalidate()
		}
		if beside != nil {
			beside.Invalidate()
		}
	}
	// Reading the computer's fonts takes a moment; it is done by the time
	// the popup is first asked for.
	go func() {
		d.theme.Shaper = ui.NewShaper()
		close(d.fonts)
	}()

	d.desk = &platform.Desk{MaxText: store.MaxText, Copied: func(c platform.Copy) { d.copied(c) }, Open: d.toggle, Menu: d.menu, Trouble: func(what string) { log.Print(what) }}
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
// else wants it.
func background(run *exec.Cmd) {
	run.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000040 /* IDLE_PRIORITY_CLASS */}
}

// What the last row says where a picture's text was asked for and Windows
// can read none.
const noReaderNote = "Windows has no text recognition for a language of this computer."

// What the user is told, once, where Windows can read no text in pictures.
// Windows shows about four lines of a message; this one fits.
const (
	noReaderTitle = "nclip keeps your pictures private"
	noReaderText  = "Windows has no language for reading text in pictures yet, so nclip gives none to AIs. " +
		"Add one in Settings, Time & language, and they are read."
)

// configure is the settings page saving a changed configuration; d.mu is
// held. The file is written, and the watcher goes by it at once: the tray
// icon names the default persona, and another hotkey opens the popup. A
// hotkey that can't be one changes nothing. One that turns out not to be
// free, which Windows says a moment later, is taken back: the one before
// stays, in the file too, and the page says so.
func (d *daemon) configure(c app.Config) error {
	before := app.LoadConfig(d.home)
	hotkey, err := platform.ParseHotkey(c.Hotkey)
	if err != nil {
		return err
	}
	c.Hotkey = hotkey.String() // however it was typed
	if err := app.SaveConfig(d.home, c); err != nil {
		return err
	}
	d.theme.SetDark(app.LoadConfig(d.home).Dark(platform.DarkMode()))
	d.setTray()
	if c.Hotkey != before.Hotkey {
		d.desk.SetHotkey(hotkey, func(err error) {
			if err == nil {
				return
			}
			go func() { // the desk's thread is not to wait for the popup
				d.mu.Lock()
				now := app.LoadConfig(d.home)
				now.Hotkey = before.Hotkey
				if err := app.SaveConfig(d.home, now); err != nil {
					log.Print("the hotkey was not set back in config.json: ", err)
				}
				d.model.SettingsChanged(c.Hotkey + " is not free: another program has it. The hotkey is still " + before.Hotkey + ".")
				d.mu.Unlock()
				d.redraw()
			}()
		})
	}
	return nil
}

// call is toggle, and with settings it is Settings in the tray icon's menu:
// the popup comes up with its settings page, or shows it if it is up.
func (d *daemon) call(settings bool) {
	d.mu.Lock()
	if d.shown && settings {
		d.model.Escape() // out of the tag line or the help, if it is there
		d.model.Command('S')
		hwnd := d.hwnd
		d.mu.Unlock()
		d.redraw()
		if hwnd != 0 {
			go platform.Activate(hwnd)
		}
		return
	}
	if d.shown {
		hwnd, target := d.hwnd, d.target
		if hwnd != 0 {
			d.gone()
		}
		d.mu.Unlock()
		if hwnd != 0 {
			go leave(hwnd, target)
		}
		return
	}
	// A click on the tray icon takes the keyboard from the popup first,
	// which hides it; that click is not to open it again. And while an
	// entry is on its way into its window, the popup stays away: it would
	// come between the two.
	if !settings && time.Since(d.lost) < 300*time.Millisecond || d.pasting {
		d.mu.Unlock()
		return
	}
	if d.waiting.Load() {
		// Pictures wait for Windows to have a language to read them in:
		// this is a moment to see whether it has one now.
		select {
		case d.unread <- struct{}{}:
		default:
		}
	}
	cfg := app.LoadConfig(d.home)
	dark := cfg.Dark(platform.DarkMode())
	d.theme.SetDark(dark)
	d.model.Active = cfg.Active
	d.model.Translator, d.model.Beside = nutsTranslator(), cfg.Translation == app.SideBySide
	d.model.Open(cfg.Personas)
	d.ui.Opened()
	if settings {
		d.model.Command('S')
	}
	d.target, d.shown = d.desk.Target(), true
	d.uses++
	// The popup comes up at the mouse pointer, on the pointer's screen.
	d.at, d.on = platform.Pointer()
	at, on := d.at, d.on
	d.want = image.Point{}
	// The panel gets the room beside the popup, where that is going to be.
	d.ui.PanelMax = d.place.Most(platform.PopupRect(on, at), on.Work, on.DPI)
	if d.window == nil {
		// The first time: the window is made, and shows itself when it is there.
		w := new(gio.Window)
		w.Option(gio.Title("nclip"), gio.Decorated(false), gio.Size(unit.Dp(960), unit.Dp(678)))
		d.window, d.asked = w, time.Now()
		d.mu.Unlock()
		go d.loop(w)
		return
	}
	w, hwnd := d.window, d.hwnd
	d.mu.Unlock()
	if hwnd == 0 {
		return // still being made
	}
	platform.PlacePopup(hwnd, on, at, dark)
	// The new list is drawn before the window shows, so that it does not
	// come up with what it showed last.
	select {
	case <-d.drawn:
	default:
	}
	w.Invalidate()
	select {
	case <-d.drawn:
	case <-time.After(150 * time.Millisecond):
	}
	platform.ShowPopup(hwnd)
}

// insert is the Insert key in the popup's window, which marks like Space.
// It is called on the window's own thread, which is not to wait for
// anything.
func (d *daemon) insert() {
	go func() {
		d.mu.Lock()
		if d.shown {
			d.ui.Insert()
		}
		d.mu.Unlock()
		d.redraw()
	}()
}

// leave gives the keyboard back to the window the popup was called from
// and hides the popup. In this order: only the program in front may put
// another in front.
func leave(hwnd, target uintptr) bool {
	back := platform.Activate(target)
	platform.HidePopup(hwnd)
	return back
}

// escape is called by the popup for Esc on the list; d.mu is held.
func (d *daemon) escape() {
	d.gone()
	go leave(d.hwnd, d.target)
}

// send puts one thing after the other on the clipboard and types each into
// the window the popup was called from, as paste says. Most often it is
// one. d.mu is held.
func (d *daemon) send(clips []platform.Clip, _ popup.Form) {
	d.gone()
	d.pasting = true
	hwnd, target := d.hwnd, d.target
	go func() {
		defer func() {
			d.mu.Lock()
			d.pasting = false
			d.mu.Unlock()
		}()
		for i, clip := range clips {
			if i > 0 {
				time.Sleep(between)
			}
			mark, err := platform.SetClipboard(clip)
			if err != nil {
				log.Print("pasting: ", err)
				if i == 0 {
					leave(hwnd, target)
				}
				return
			}
			sequence := platform.ClipboardSequence()
			if i == 0 && !leave(hwnd, target) {
				log.Print("pasting: the window the popup was called from did not come back to the front; the entry is on the clipboard")
				return
			}
			held, err := platform.PasteInto(target, sequence, mark)
			if err != nil {
				log.Print("pasting: ", err)
				return
			}
			if held != "" {
				log.Print("pasting: ", held, " was still down; nclip let go of it and pasted")
			}
		}
	}()
}

// panel keeps the panel's window in step with the popup: there while the
// popup shows the preview or the details, with the entry that is selected,
// and gone otherwise. d.mu is held, in loop, after a frame was laid out.
func (d *daemon) panel() {
	switch up := d.model.Panel(); {
	case up && d.beside == nil:
		// The first time: the window is made. It is placed and shown once
		// it has drawn what it is to show and so knows how large to be.
		w := new(gio.Window)
		w.Option(gio.Title("nclip panel"), gio.Decorated(false), gio.Size(unit.Dp(600), unit.Dp(300)))
		d.beside = w
		go d.besideLoop(w)
	case up:
		d.beside.Invalidate()
	case d.want != (image.Point{}):
		d.away()
	}
}

// away takes the panel's window away, noting where it was left; d.mu is
// held.
func (d *daemon) away() {
	d.want, d.carried = image.Point{}, false
	if hwnd := d.bhwnd; hwnd != 0 {
		d.moves.do(func() { d.unplace(hwnd) })
	}
}

// placeBeside puts the panel's window beside the popup, as large as its
// content wants it, and shows it; one of moves.
func (d *daemon) placeBeside(hwnd uintptr, uses int, want image.Point) {
	d.mu.Lock()
	of := d.hwnd
	d.mu.Unlock()
	list, found := platform.WindowRect(of), platform.WindowRect(hwnd)
	d.mu.Lock()
	if uses != d.uses || !d.shown || !d.model.Panel() || list.Empty() {
		d.mu.Unlock()
		return
	}
	d.left(found)
	to := d.place.Beside(list, d.on.Work, want, d.on.DPI)
	dark, w := d.theme.Dark, d.beside
	d.mu.Unlock()
	// A preview that was moved far from the popup can be on another screen.
	on := platform.ScreenAt(to)
	if !on.Work.Empty() {
		to = popup.Inward(to, on.Work)
	}
	// What the preview wants was measured where its window was. On a screen
	// with another scaling everything has another size: the window is
	// brought there unseen, and asked again.
	d.mu.Lock()
	carry := !d.carried && platform.ScreenOf(hwnd).DPI != on.DPI
	if carry {
		d.carried, d.want = true, image.Point{}
	} else {
		d.carried, d.list, d.placed = false, list, to
	}
	d.mu.Unlock()
	if carry {
		platform.MoveWindow(hwnd, to)
	} else {
		platform.ShowBeside(hwnd, to, dark)
	}
	if w != nil {
		w.Invalidate()
	}
}

// unplace hides the panel's window, noting where it was left; one of
// moves.
func (d *daemon) unplace(hwnd uintptr) {
	found := platform.WindowRect(hwnd)
	d.mu.Lock()
	d.left(found)
	d.placed = image.Rectangle{}
	d.mu.Unlock()
	platform.HidePopup(hwnd)
}

// left looks whether the panel's window is still where it was put. If
// not, someone moved it or made it another size: that is remembered, as its
// place counted from the popup's corner and as the largest it gets. d.mu is
// held, in one of moves.
func (d *daemon) left(found image.Rectangle) {
	if d.placed.Empty() || found.Empty() || found == d.placed {
		return
	}
	d.place = d.place.Left(d.list, d.placed, found, d.on.DPI)
	d.placed = found
	d.ui.PanelMax = d.place.Most(d.list, d.on.Work, d.on.DPI)
	d.save()
}

// keyboardBack gives the keyboard back to the popup when the preview's
// window has it: Windows gives it to a window that is made or clicked, and
// to one that is moved or made another size with the mouse, which is waited
// out here. The keys are the popup's all the time. One of moves.
func (d *daemon) keyboardBack() {
	for platform.MouseHeld() {
		time.Sleep(20 * time.Millisecond)
	}
	d.mu.Lock()
	of, hwnd, target, shown := d.hwnd, d.bhwnd, d.target, d.shown
	d.mu.Unlock()
	if hwnd == 0 || !platform.InFront(hwnd) {
		return
	}
	if !shown {
		// The popup went away while the panel's window was being made.
		platform.Activate(target)
		return
	}
	found := platform.WindowRect(hwnd)
	d.mu.Lock()
	d.left(found)
	d.mu.Unlock()
	platform.Activate(of)
	platform.Above(hwnd)
	d.redraw()
}

// besideLoop takes the events of the panel's window and draws it, until
// the window is closed.
func (d *daemon) besideLoop(w *gio.Window) {
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case gio.Win32ViewEvent:
			if e.HWND == 0 {
				continue
			}
			// The window is there, shown by Gio as an ordinary window with
			// the keyboard. It is hidden until it is placed, and the
			// keyboard goes back to the popup.
			w.Run(func() { platform.PreparePopup(e.HWND) })
			d.mu.Lock()
			d.bhwnd = e.HWND
			d.mu.Unlock()
			d.moves.do(d.keyboardBack)
		case gio.ConfigEvent:
			d.mu.Lock()
			got := e.Config.Focused && !d.bfocused
			lost := !e.Config.Focused && d.bfocused && !platform.OursInFront()
			d.bfocused = e.Config.Focused
			if lost && d.shown {
				// Another program's window was clicked.
				d.gone()
				d.lost = time.Now()
				go platform.HidePopup(d.hwnd)
			}
			d.mu.Unlock()
			if got {
				d.moves.do(d.keyboardBack)
			}
		case gio.FrameEvent:
			gtx := scaled(gio.NewContext(&ops, e))
			d.mu.Lock()
			if d.shown && d.model.Panel() {
				d.ui.LayoutPanel(gtx)
				if want, hwnd, uses := d.ui.PanelWant, d.bhwnd, d.uses; want != d.want && want != (image.Point{}) && hwnd != 0 {
					d.want = want
					d.moves.do(func() { d.placeBeside(hwnd, uses, want) })
				}
			} else {
				d.ui.Blank(gtx)
			}
			d.mu.Unlock()
			e.Frame(gtx.Ops)
		case gio.DestroyEvent:
			// Closed, as with Alt+F4; the next time it is made anew.
			d.mu.Lock()
			d.beside, d.bhwnd, d.bfocused, d.placed, d.want = nil, 0, false, image.Rectangle{}, image.Point{}
			d.mu.Unlock()
			return
		}
	}
}

// loop takes the popup window's events and draws it, until the window is
// closed.
func (d *daemon) loop(w *gio.Window) {
	<-d.fonts
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case gio.Win32ViewEvent:
			if e.HWND == 0 {
				continue
			}
			// The window is there. Gio has shown it as an ordinary window;
			// make it the popup before it is seen.
			d.mu.Lock()
			d.hwnd = e.HWND
			on, at, dark := d.on, d.at, d.theme.Dark
			d.mu.Unlock()
			w.Run(func() {
				platform.PreparePopup(e.HWND)
				platform.OnInsert(e.HWND, d.insert)
				platform.PlacePopup(e.HWND, on, at, dark)
				platform.ShowPopup(e.HWND)
			})
		case gio.ConfigEvent:
			// Another window was clicked: the popup goes away. Making the
			// window the popup takes the keyboard from it for a moment too,
			// and that is heard here only after it has it back; and the
			// preview's window takes it when it is made, clicked or moved.
			// So the popup goes away only if neither of the two is in front.
			d.mu.Lock()
			lost := d.focused && !e.Config.Focused && !platform.OursInFront()
			if beside := d.bhwnd; e.Config.Focused && !d.focused && beside != 0 && !d.placed.Empty() {
				// Clicked, the popup came above the preview that may lie
				// over it.
				d.moves.do(func() { platform.Above(beside) })
			}
			d.focused = e.Config.Focused
			if lost && d.shown {
				d.gone()
				d.lost = time.Now()
				go platform.HidePopup(d.hwnd)
			}
			d.mu.Unlock()
		case gio.FrameEvent:
			gtx := scaled(gio.NewContext(&ops, e))
			d.mu.Lock()
			if d.shown {
				d.ui.Layout(gtx)
			}
			if d.shown { // still, after its keys
				d.panel()
			} else {
				d.ui.Blank(gtx)
			}
			asked := d.asked
			d.asked = time.Time{}
			d.mu.Unlock()
			e.Frame(gtx.Ops)
			if !asked.IsZero() {
				log.Printf("the popup's window was made in %d ms", time.Since(asked).Milliseconds())
			}
			select {
			case d.drawn <- struct{}{}:
			default:
			}
		case gio.DestroyEvent:
			// Closed, as with Alt+F4; the next time it is made anew.
			d.mu.Lock()
			d.window, d.hwnd, d.shown, d.focused = nil, 0, false, false
			d.mu.Unlock()
			return
		}
	}
}

// scaled is a frame of one of nclip's windows, drawn no larger than at
// 125 %: Gio counts by the scaling of the screen the window is on, and the
// places of the windows by platform.Screen's DPI, which stops there.
func scaled(gtx layout.Context) layout.Context {
	most := float32(platform.MostDPI) / 96
	gtx.Metric.PxPerDp = min(gtx.Metric.PxPerDp, most)
	gtx.Metric.PxPerSp = min(gtx.Metric.PxPerSp, most)
	return gtx
}
