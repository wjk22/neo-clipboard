package main

import (
	"log"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	gio "gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
	"github.com/wjk22/neo-clipboard/internal/ui"
)

// daemon is nclipd at work: the desk that hears copies, the hotkey and the
// tray icon, and the popup.
//
// Three threads meet here. The desk's calls copied, toggle and menu. The
// popup's window has its own, which belongs to Gio. And loop, between the
// two, takes the window's events and draws. Whatever asks something of the
// window from loop does so in a goroutine of its own: the window answers
// only once loop is back waiting for its next event.
type daemon struct {
	home   string
	store  *store.Store
	desk   *platform.Desk
	seen   echo
	paused atomic.Bool
	fonts  chan struct{} // closed when the fonts are read
	drawn  chan struct{} // gets a token with every frame drawn

	mu      sync.Mutex // guards what follows
	model   *popup.Model
	ui      *ui.UI
	theme   *ui.Theme
	window  *gio.Window // nil until the popup is first asked for
	hwnd    uintptr     // the window's handle; 0 while it is being made
	shown   bool        // the popup is up, or coming up
	focused bool        // the popup has the keyboard
	large   bool        // the window has the preview's size
	target  uintptr     // the window the popup was called from: where Enter pastes
	lost    time.Time   // when the popup went away because another window was clicked
	asked   time.Time   // when the popup was first asked for, to say how long its window took
}

// gone notes that the popup is no longer up, and gives back the memory its
// pictures and texts took; d.mu is held.
func (d *daemon) gone() {
	d.shown = false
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
	d.model = &popup.Model{Store: s, Now: time.Now, Columns: state.View == "columns", Persona: state.Persona, Active: cfg.Active}
	d.theme = &ui.Theme{}
	d.theme.SetDark(platform.DarkMode())
	d.ui = ui.New(d.model, d.theme)
	d.ui.Paste, d.ui.Hide, d.ui.Remember, d.ui.Paused = d.paste, d.escape, d.remember, d.paused.Load
	d.ui.Invalidate = func() {
		d.mu.Lock()
		w := d.window
		d.mu.Unlock()
		if w != nil {
			w.Invalidate()
		}
	}
	// Reading the computer's fonts takes a moment; it is done by the time
	// the popup is first asked for.
	go func() {
		d.theme.Shaper = ui.NewShaper()
		close(d.fonts)
	}()

	d.desk = &platform.Desk{Copied: d.copied, Open: d.toggle, Menu: d.menu, Trouble: func(what string) { log.Print(what) }}
	hotkey, err := platform.ParseHotkey(cfg.Hotkey)
	if err != nil {
		log.Print("no hotkey: ", err)
	}
	d.desk.Hotkey = hotkey
	d.desk.SetTray(tip(cfg.Active, false), false)
	return d.desk.Run()
}

// tip is what the tray icon says when pointed at.
func tip(persona string, paused bool) string {
	t := "nclip · " + persona
	if paused {
		t += " · paused"
	}
	return t
}

// copied records a copy.
func (d *daemon) copied(c platform.Copy) {
	// What nclip put on the clipboard itself is in the history already, or,
	// like the recovery words, must never get there.
	if c.Own || d.paused.Load() {
		return
	}
	n := entry(c, app.LoadConfig(d.home).Active, time.Now())
	if d.seen.again(n) {
		return
	}
	if _, err := d.store.Add(n); err != nil {
		log.Print("a copy was not recorded: ", err)
	}
}

// menu is the tray icon's menu: the personas, Pause and Quit.
func (d *daemon) menu() []platform.Item {
	cfg := app.LoadConfig(d.home)
	var items []platform.Item
	for _, p := range cfg.Personas {
		items = append(items, platform.Item{Text: p, Checked: p == cfg.Active, Choice: true, Do: func() { d.choose(p) }})
	}
	return append(items,
		platform.Item{Line: true},
		platform.Item{Text: "Pause", Checked: d.paused.Load(), Do: func() {
			paused := !d.paused.Load()
			d.paused.Store(paused)
			d.desk.SetTray(tip(app.LoadConfig(d.home).Active, paused), paused)
			d.redraw()
		}},
		platform.Item{Text: "Quit", Do: d.desk.Quit},
	)
}

// choose makes a persona the one new copies belong to.
func (d *daemon) choose(persona string) {
	if err := app.SetActive(d.home, persona); err != nil {
		log.Print("the persona was not changed: ", err)
		return
	}
	d.mu.Lock()
	d.model.SetActive(persona)
	d.save()
	d.mu.Unlock()
	d.desk.SetTray(tip(persona, d.paused.Load()), d.paused.Load())
	d.redraw()
}

func (d *daemon) redraw() { d.ui.Invalidate() }

// save remembers the popup's view and persona; d.mu is held.
func (d *daemon) save() {
	view := "plain"
	if d.model.Columns {
		view = "columns"
	}
	if err := app.SaveState(d.home, app.State{View: view, Persona: d.model.Persona}); err != nil {
		log.Print("the popup's view was not remembered: ", err)
	}
}

// remember is called by the popup when its view or its persona changed;
// d.mu is held.
func (d *daemon) remember() {
	d.save()
	if active := d.model.Active; active != "" && active != app.LoadConfig(d.home).Active {
		if err := app.SetActive(d.home, active); err != nil {
			log.Print("the persona was not changed: ", err)
		}
		d.desk.SetTray(tip(active, d.paused.Load()), d.paused.Load())
	}
}

// toggle brings the popup up, or takes it away if it is up: the hotkey was
// pressed or the tray icon clicked.
func (d *daemon) toggle() {
	d.mu.Lock()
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
	// which hides it; that click is not to open it again.
	if time.Since(d.lost) < 300*time.Millisecond {
		d.mu.Unlock()
		return
	}
	cfg := app.LoadConfig(d.home)
	dark := platform.DarkMode()
	d.theme.SetDark(dark)
	d.model.Active = cfg.Active
	d.model.Open(cfg.Personas)
	d.ui.Opened()
	d.target, d.shown, d.large = d.desk.Target(), true, false
	target := d.target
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
	platform.PlacePopup(hwnd, target, false, dark)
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

// paste is called by the popup for Enter: the entry goes on the clipboard
// and from there into the window the popup was called from. d.mu is held.
func (d *daemon) paste(e store.Entry) {
	clip := platform.Clip{Private: e.Secret()}
	switch e.Kind {
	case store.Picture:
		file, err := os.ReadFile(d.store.Path(e))
		if err != nil {
			d.model.Note = "This picture's file can't be read."
			log.Print("pasting a picture: ", err)
			return
		}
		clip.PNG = file
	case store.File:
		clip.Files = strings.Split(e.Content, "\n")
	default:
		clip.Text = e.Content
	}
	d.gone()
	hwnd, target := d.hwnd, d.target
	go func() {
		if err := platform.SetClipboard(clip); err != nil {
			log.Print("pasting: ", err)
			leave(hwnd, target)
			return
		}
		if !leave(hwnd, target) {
			log.Print("pasting: the window the popup was called from did not come back to the front; the entry is on the clipboard")
			return
		}
		if err := platform.SendPaste(); err != nil {
			log.Print("pasting: ", err)
		}
	}()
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
			target, dark := d.target, d.theme.Dark
			d.mu.Unlock()
			w.Run(func() {
				platform.PreparePopup(e.HWND)
				platform.PlacePopup(e.HWND, target, false, dark)
				platform.ShowPopup(e.HWND)
			})
		case gio.ConfigEvent:
			// Another window was clicked: the popup goes away.
			d.mu.Lock()
			lost := d.focused && !e.Config.Focused
			d.focused = e.Config.Focused
			if lost && d.shown {
				d.gone()
				d.lost = time.Now()
				go platform.HidePopup(d.hwnd)
			}
			d.mu.Unlock()
		case gio.FrameEvent:
			gtx := gio.NewContext(&ops, e)
			d.mu.Lock()
			if d.shown {
				d.ui.Layout(gtx)
				// The preview gets a large window, everything else the ordinary one.
				if large := d.model.Behind() == popup.Preview; large != d.large && d.shown {
					d.large = large
					hwnd, dark := d.hwnd, d.theme.Dark
					go w.Run(func() { platform.PlacePopup(hwnd, hwnd, large, dark) })
				}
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
