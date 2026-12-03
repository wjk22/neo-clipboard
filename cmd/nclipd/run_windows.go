package main

import (
	"errors"
	"image"
	"log"
	"os"
	"os/exec"
	"runtime/debug"
	"slices"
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
	d.model = &popup.Model{Store: s, Now: time.Now, Columns: state.View == "columns", Persona: state.Persona, Active: cfg.Active}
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
	d.theme.SetDark(platform.DarkMode())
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

	d.desk = &platform.Desk{MaxText: store.MaxText, Copied: d.copied, Open: d.toggle, Menu: d.menu, Trouble: func(what string) { log.Print(what) }}
	go d.reader()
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
	from := ""
	if c.App != "" {
		from = " from " + c.App
	}
	if c.TooLong {
		log.Printf("a text%s is over 1 MB and was not recorded", from)
		return
	}
	for _, form := range c.LeftOut {
		log.Printf("a text%s was recorded without its %s, which is over %d MB", from, form, platform.RichLimit(store.MaxText)>>20)
	}
	cfg := app.LoadConfig(d.home)
	if c.App != "" && slices.Contains(cfg.Ignore, c.App) {
		return // a program the settings say not to record
	}
	n := entry(c, cfg.Active, c.At)
	again := d.seen.again(n)
	defer func() { d.seen.done(time.Now()) }()
	if again {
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
//
// Where Windows has no language to read text in, that run ends at once and
// the pictures stay unread: kept from AIs, and pasted as a secret is. The
// log says so once per start, and the user is told once, ever. Nothing is
// tried over and over: the next run comes with the next picture copied,
// with the next time the popup opens, and with the next start, and it reads
// them all once Windows has a language.
func (d *daemon) reader() {
	told := false
	for range d.unread {
		err := readRun(0x00000040 /* IDLE_PRIORITY_CLASS */)
		d.waiting.Store(errors.Is(err, app.ErrNoReader))
		switch {
		case errors.Is(err, app.ErrNoReader):
			if !told {
				log.Print("pictures are not read and stay private: ", err)
				told = true
			}
			d.tellNoReader()
		case err != nil:
			log.Print("reading text in pictures: ", err)
		}
	}
}

// What the user is told, once, where Windows can read no text in pictures.
// Windows shows about four lines of a message; this one fits.
const (
	noReaderTitle = "nclip keeps your pictures private"
	noReaderText  = "Windows has no language for reading text in pictures yet, so nclip gives none to AIs. " +
		"Add one in Settings, Time & language, and they are read."
)

// tellNoReader shows that message, unless it was shown before on this
// computer.
func (d *daemon) tellNoReader() {
	d.mu.Lock() // the popup saves into the same file
	first, err := app.FirstNoReader(d.home)
	d.mu.Unlock()
	if err != nil {
		log.Print("that pictures stay private was not shown: ", err)
	}
	if first {
		d.desk.Notify(noReaderTitle, noReaderText)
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
		return app.ErrNoReader
	}
	return err
}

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
	d.desk.SetTray(tip(app.LoadConfig(d.home).Active, d.paused.Load()), d.paused.Load())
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

// show opens a folder in the Explorer or config.json in Notepad, for the
// settings page; d.mu is held. Their window comes to the front, and the
// popup goes away as it does when another window is clicked.
func (d *daemon) show(path string) error {
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		return platform.EditFile(path)
	}
	if err := os.MkdirAll(path, 0o700); err != nil { // the pictures' folder before the first picture
		return err
	}
	return platform.OpenFolder(path)
}

// menu is the tray icon's menu: the personas, Settings, Pause and Quit.
func (d *daemon) menu() []platform.Item {
	cfg := app.LoadConfig(d.home)
	var items []platform.Item
	for _, p := range cfg.Personas {
		items = append(items, platform.Item{Text: p, Checked: p == cfg.Active, Choice: true, Do: func() { d.choose(p) }})
	}
	return append(items,
		platform.Item{Line: true},
		platform.Item{Text: "Settings…", Do: func() { d.call(true) }},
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

// save remembers the popup's view and persona and where its panel was
// left; d.mu is held.
func (d *daemon) save() {
	view := "plain"
	if d.model.Columns {
		view = "columns"
	}
	state := app.LoadState(d.home) // what else is remembered there stays
	state.View, state.Persona = view, d.model.Persona
	state.Preview = app.Place{Moved: d.place.Moved, DX: d.place.Offset.X, DY: d.place.Offset.Y, Width: d.place.Size.X, Height: d.place.Size.Y}
	if err := app.SaveState(d.home, state); err != nil {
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
func (d *daemon) toggle() { d.call(false) }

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
	dark := platform.DarkMode()
	d.theme.SetDark(dark)
	d.model.Active = cfg.Active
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

// noted are the entries the popup's list gets as the history has them now.
func (d *daemon) noted(now []store.Entry) {
	for _, e := range now {
		d.model.Replace(e)
	}
}

// paste is called by the popup for Enter, Shift+Enter and Ctrl+Enter: the
// marked entries, or the selected one, go on the clipboard in the form
// asked for and from there into the window the popup was called from, and
// into no other: if that window is not in front at the end, or the
// clipboard is no longer what was put there, nothing is typed. What goes
// there are the entries as the history has them now; see onto and clips.
//
// A picture whose text is asked for and that was not looked at yet is read
// right now, and the paste is done when that is done, if the popup is still
// where it was then: the same search, the same entries selected and marked,
// the same view. The same keys again meanwhile do not read it a second
// time; it is the popup of that last asking that counts. d.mu is held.
func (d *daemon) paste(ids []int64, form popup.Form) {
	if !d.shown || d.pasting {
		return
	}
	now, out, err := clips(d.store, ids, form)
	d.noted(now)
	var unread unreadError
	switch {
	case errors.Is(err, store.ErrNotFound):
		d.model.Note = "This entry is no longer in the history."
	case errors.As(err, &unread):
		d.model.Note = readingNote
		_, running := d.reads[unread.id]
		if d.reads == nil {
			d.reads = map[int64]asked{}
		}
		d.reads[unread.id] = asked{d.uses, d.model.Spot()}
		if running {
			return // asked for a moment ago, and on its way: it is read once
		}
		go d.readThenPaste(unread.id, ids, form)
	case errors.Is(err, errNoText):
		d.model.Note = "There is no text in this picture."
	case err != nil:
		d.model.Note = "This picture's file can't be read."
		log.Print("pasting a picture: ", err)
	default:
		d.send(out)
	}
}

// readingNote is what the last row says while a picture is read for its
// text to be pasted.
const readingNote = "Reading the picture's text …"

// asked is where the popup was when the text of a picture that is still
// being read was last asked for.
type asked struct {
	uses int
	spot popup.Spot
}

// readThenPaste has one picture read and then does the paste that waited
// for its text, if the popup is still where it was when that was asked.
func (d *daemon) readThenPaste(id int64, ids []int64, form popup.Form) {
	err := readRun(0, store.Number(id))
	read, got := d.store.Get(id)
	d.mu.Lock()
	defer d.redraw() // after the lock is let go
	defer d.mu.Unlock()
	last := d.reads[id]
	delete(d.reads, id)
	if got == nil {
		d.model.Replace(read)
	}
	if !d.shown || d.uses != last.uses || d.model.Spot() != last.spot {
		// The popup has gone on to something else: nothing is pasted.
		if d.model.Note == readingNote {
			d.model.Note = ""
		}
		return
	}
	switch {
	case errors.Is(err, app.ErrNoReader):
		d.model.Note = "Windows has no text recognition for a language of this computer."
	case err != nil || got != nil || !read.Read:
		d.model.Note = "This picture's text could not be read."
		log.Print("reading a picture's text to paste it: ", errors.Join(err, got))
	default:
		d.model.Note = ""
		d.paste(ids, form)
	}
}

// between is how long the window that is pasted into is given to take one
// paste before the next is put on the clipboard.
const between = 400 * time.Millisecond

// send puts one thing after the other on the clipboard and types each into
// the window the popup was called from, as paste says. Most often it is
// one. d.mu is held.
func (d *daemon) send(clips []platform.Clip) {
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
			if err := platform.PasteInto(target, sequence, mark); err != nil {
				log.Print("pasting: ", err)
				return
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
