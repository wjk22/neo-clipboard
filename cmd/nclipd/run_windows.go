package main

import (
	"errors"
	"image"
	"log"
	"os"
	"os/exec"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
// only once loop is back waiting for its next event. Moving the window for
// the preview is such a thing; those moves go one after the other, in moves.
type daemon struct {
	home   string
	store  *store.Store
	desk   *platform.Desk
	seen   echo
	paused atomic.Bool
	fonts  chan struct{} // closed when the fonts are read
	unread chan struct{} // gets a token when a picture was stored: its text is to be read
	drawn  chan struct{} // gets a token with every frame drawn

	mu      sync.Mutex // guards what follows
	model   *popup.Model
	ui      *ui.UI
	theme   *ui.Theme
	window  *gio.Window // nil until the popup is first asked for
	hwnd    uintptr     // the window's handle; 0 while it is being made
	shown   bool        // the popup is up, or coming up
	uses    int         // counts the popup's uses; what was asked of the window for an earlier one is dropped
	focused bool        // the popup has the keyboard
	pasting bool        // an entry is on its way into the window the popup was called from
	target  uintptr     // the window the popup was called from: where Enter pastes
	lost    time.Time   // when the popup went away because another window was clicked
	asked   time.Time   // when the popup was first asked for, to say how long its window took

	// The preview's window: as large as what it shows, inside its frame.
	at          image.Point          // where the mouse pointer was when the popup was called
	on          platform.Screen      // the screen the pointer was on: the popup's
	places      map[string]app.Place // where the preview was left, by the screen the popup was on
	frame, work image.Rectangle      // the preview's frame for this use, and what its screen leaves to programs
	list        image.Rectangle      // where the popup's window was before it became the preview; empty while it is none
	placed      image.Rectangle      // where the preview's window was put last
	want        image.Point          // the size the preview asked for then
	moves       line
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
	d.shown, d.want = false, image.Point{}
	if !d.list.Empty() {
		// It goes as the preview: note where that was left.
		hwnd, uses := d.hwnd, d.uses
		d.moves.do(func() { d.left(hwnd, uses) })
	}
	d.ui.Release()
	go func() {
		time.Sleep(2 * time.Second)
		debug.FreeOSMemory()
	}()
}

func run(home string, s *store.Store) error {
	cfg := app.LoadConfig(home)
	state := app.LoadState(home)
	d := &daemon{home: home, store: s, fonts: make(chan struct{}), drawn: make(chan struct{}, 1), places: state.Preview}
	// The pictures that are in the history already are read first.
	d.unread = make(chan struct{}, 1)
	d.unread <- struct{}{}
	go d.reader()
	if d.places == nil {
		d.places = map[string]app.Place{}
	}
	d.moves.wake = make(chan struct{}, 1)
	go d.moves.run()
	d.model = &popup.Model{Store: s, Now: time.Now, Columns: state.View == "columns", Persona: state.Persona, Active: cfg.Active}
	d.theme = &ui.Theme{}
	d.theme.SetDark(platform.DarkMode())
	d.ui = ui.New(d.model, d.theme)
	d.ui.Paste, d.ui.Hide, d.ui.Remember, d.ui.Paused = d.paste, d.escape, d.remember, d.paused.Load
	d.ui.PasteText = d.pasteText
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
	if hotkey, err := platform.ParseHotkey(cfg.Hotkey); err != nil {
		log.Print("no hotkey: ", err)
	} else {
		d.desk.Hotkey = hotkey
	}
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
		return
	}
	if n.Kind == store.Picture {
		select {
		case d.unread <- struct{}{}:
		default: // it is asked for already
		}
	}
}

// reader has the text in pictures read whenever there is a picture to read.
// The reading is done by another run of this program, "nclipd --read", that
// Windows gives the processor only when nothing else wants it: reading a
// picture is work, and neither copying nor anything else on the computer is
// to wait for it. That run reads one picture after the other and ends.
func (d *daemon) reader() {
	for range d.unread {
		err := readRun(0x00000040 /* IDLE_PRIORITY_CLASS */)
		if errors.Is(err, platform.ErrNoReader) {
			return // the other run has written why; a start of nclipd tries again
		}
		if err != nil {
			log.Print("reading text in pictures: ", err)
		}
	}
}

// readRun starts "nclipd --read" and waits for its end.
func readRun(priority uint32, picture ...string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	run := exec.Command(self, append([]string{"--read"}, picture...)...)
	run.SysProcAttr = &syscall.SysProcAttr{CreationFlags: priority}
	err = run.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == readNoReader {
		return platform.ErrNoReader
	}
	return err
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

// save remembers the popup's view and persona and where its preview was
// left; d.mu is held.
func (d *daemon) save() {
	view := "plain"
	if d.model.Columns {
		view = "columns"
	}
	if err := app.SaveState(d.home, app.State{View: view, Persona: d.model.Persona, Preview: d.places}); err != nil {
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
	// which hides it; that click is not to open it again. And while an
	// entry is on its way into its window, the popup stays away: it would
	// come between the two.
	if time.Since(d.lost) < 300*time.Millisecond || d.pasting {
		d.mu.Unlock()
		return
	}
	cfg := app.LoadConfig(d.home)
	dark := platform.DarkMode()
	d.theme.SetDark(dark)
	d.model.Active = cfg.Active
	d.model.Open(cfg.Personas)
	d.ui.Opened()
	d.target, d.shown = d.desk.Target(), true
	d.uses++
	// The popup comes up at the mouse pointer, on the pointer's screen; the
	// frame is the one its preview has on that screen.
	d.at, d.on = platform.Pointer()
	at, on := d.at, d.on
	screens := map[string]image.Rectangle{}
	for _, s := range platform.Screens() {
		screens[s.Name] = s.Work
	}
	p := d.places[on.Name]
	d.frame, d.work = popup.Frame(popup.Place{Screen: p.Screen, Frame: image.Rect(p.X, p.Y, p.X+p.Width, p.Y+p.Height)}, on.Work, screens)
	d.list, d.placed, d.want = image.Rectangle{}, image.Rectangle{}, image.Point{}
	d.ui.PreviewMax = d.frame.Size()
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
// and from there into the window the popup was called from, and into no
// other: if that window is not in front at the end, or the clipboard is no
// longer what was put there, nothing is typed. d.mu is held.
func (d *daemon) paste(e store.Entry) {
	if !d.shown || d.pasting {
		return
	}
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
	d.send(clip)
}

// pasteText is called by the popup for Shift+Enter: of a picture, what is
// written in it is pasted, as a text and as safely as Enter pastes. Any other
// entry is pasted as Enter does. A picture that was not looked at yet is
// read right now, and its text is pasted when that is done, if the popup is
// still up with that picture selected. d.mu is held.
func (d *daemon) pasteText(e store.Entry) {
	switch {
	case e.Kind != store.Picture:
		d.paste(e)
	case !d.shown || d.pasting:
	case e.Read && e.Text == "":
		d.model.Note = "There is no text in this picture."
	case e.Read:
		d.send(platform.Clip{Text: e.Text, Private: e.Secret()})
	default:
		d.model.Note = "Reading the picture's text …"
		uses := d.uses
		go func() {
			err := readRun(0, store.Number(e.ID))
			read, got := d.store.Get(e.ID)
			d.mu.Lock()
			defer d.redraw() // after the lock is let go
			defer d.mu.Unlock()
			if got == nil {
				d.model.Replace(read)
			}
			if now, _ := d.model.Current(); !d.shown || d.uses != uses || now.ID != e.ID {
				return // the popup has gone on to something else
			}
			switch {
			case errors.Is(err, platform.ErrNoReader):
				d.model.Note = "Windows has no text recognition for a language of this computer."
			case err != nil || got != nil || !read.Read:
				d.model.Note = "This picture's text could not be read."
				log.Print("reading a picture's text to paste it: ", errors.Join(err, got))
			default:
				d.pasteText(read)
			}
		}()
	}
}

// send puts something on the clipboard and types it into the window the
// popup was called from, as paste says. d.mu is held.
func (d *daemon) send(clip platform.Clip) {
	d.gone()
	d.pasting = true
	hwnd, target := d.hwnd, d.target
	go func() {
		defer func() {
			d.mu.Lock()
			d.pasting = false
			d.mu.Unlock()
		}()
		mark, err := platform.SetClipboard(clip)
		if err != nil {
			log.Print("pasting: ", err)
			leave(hwnd, target)
			return
		}
		sequence := platform.ClipboardSequence()
		if !leave(hwnd, target) {
			log.Print("pasting: the window the popup was called from did not come back to the front; the entry is on the clipboard")
			return
		}
		if err := platform.PasteInto(target, sequence, mark); err != nil {
			log.Print("pasting: ", err)
		}
	}()
}

// fit asks for the window the preview wants: as large as what it shows. When
// the preview is over, the window goes back to where the list was. d.mu is
// held, in loop, after a frame was laid out.
func (d *daemon) fit() {
	hwnd, uses, want := d.hwnd, d.uses, d.ui.PreviewWant
	switch preview := d.model.Behind() == popup.Preview; {
	case preview && want != d.want && want != (image.Point{}):
		d.want = want
		d.moves.do(func() { d.place(hwnd, uses, want) })
	case !preview && d.want != (image.Point{}):
		d.want = image.Point{}
		d.moves.do(func() { d.unplace(hwnd, uses) })
	}
}

// place gives the preview its window; one of moves.
func (d *daemon) place(hwnd uintptr, uses int, want image.Point) {
	found := platform.WindowRect(hwnd)
	d.mu.Lock()
	if uses != d.uses || !d.shown {
		d.mu.Unlock()
		return
	}
	if d.list.Empty() {
		d.list = found
	} else {
		d.moved(hwnd, found)
	}
	to := popup.Fit(d.frame, d.work, want)
	d.placed = to
	w := d.window
	d.mu.Unlock()
	platform.MoveWindow(hwnd, to)
	if w != nil {
		w.Invalidate()
	}
}

// unplace puts the window back where the list was; one of moves.
func (d *daemon) unplace(hwnd uintptr, uses int) {
	found := platform.WindowRect(hwnd)
	d.mu.Lock()
	if uses != d.uses || !d.shown || d.list.Empty() {
		d.mu.Unlock()
		return
	}
	d.moved(hwnd, found)
	to := d.list
	d.list, d.placed = image.Rectangle{}, image.Rectangle{}
	d.mu.Unlock()
	platform.MoveWindow(hwnd, to)
}

// left notes where the preview's window was when the popup went away; one
// of moves.
func (d *daemon) left(hwnd uintptr, uses int) {
	found := platform.WindowRect(hwnd)
	d.mu.Lock()
	if uses == d.uses && !d.list.Empty() {
		d.moved(hwnd, found)
		d.list, d.placed = image.Rectangle{}, image.Rectangle{}
	}
	d.mu.Unlock()
}

// moved looks whether the preview's window is still where it was put. If
// not, someone moved or resized it: that is its frame from now on, and it is
// remembered for the screen the popup came up on. d.mu is held.
func (d *daemon) moved(hwnd uintptr, found image.Rectangle) {
	if d.placed.Empty() || found.Empty() || found == d.placed {
		return
	}
	on := platform.ScreenOf(hwnd)
	if on.Work.Empty() {
		return
	}
	d.frame, d.work = popup.Moved(d.frame, d.placed, found), on.Work
	d.ui.PreviewMax = d.frame.Size()
	at := d.frame.Sub(on.Work.Min)
	d.places[d.on.Name] = app.Place{Screen: on.Name, X: at.Min.X, Y: at.Min.Y, Width: at.Dx(), Height: at.Dy()}
	d.save()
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
				platform.PlacePopup(e.HWND, on, at, dark)
				platform.ShowPopup(e.HWND)
			})
		case gio.ConfigEvent:
			// Another window was clicked: the popup goes away. Making the
			// window the popup takes the keyboard from it for a moment too,
			// and that is heard here only after it has it back: the popup
			// goes away only if it is not in front.
			d.mu.Lock()
			lost := d.focused && !e.Config.Focused && !platform.InFront(d.hwnd)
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
			}
			if d.shown { // still, after its keys
				d.fit()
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
