//go:build windows || (linux && cgo) || (darwin && cgo)

package main

import (
	"errors"
	"log"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// What nclipd does the same on every desktop it has a popup on: it records
// the copies, has the pictures read, keeps the tray icon's menu, and works
// out what Enter pastes. The windows are in a file of each system.

// tip is what the tray icon says when pointed at: the persona new copies
// are for, that recording is paused, and with nuts installed whether it
// translates.
func tip(persona string, paused bool, translate string) string {
	t := "nclip · " + persona
	if paused {
		t += " · paused"
	}
	if translate != "" {
		t += " · " + translate
	}
	return t
}

// setTray has the tray icon say what tip says, as things are now. It may be
// called from anywhere, d.mu held or not.
func (d *daemon) setTray() {
	paused := d.paused.Load()
	state := app.LoadState(d.home)
	d.desk.SetTray(tip(app.LoadConfig(d.home).Active, paused, translating(state.Translate, state.TranslateLast)), paused)
}

// translating is what the tray says about translation: "Translate: en⇄pl",
// "Translate: off (en⇄pl)" with the pair it was last on for, or
// "Translate: off" before it ever was; nothing where nuts is not installed.
// On a Mac nclip does not translate yet.
func translating(pair, last string) string {
	switch {
	case nutsProgram() == "":
		return ""
	case runtime.GOOS == "darwin":
		return "Translate: not available on a Mac yet"
	case pair != "":
		return "Translate: " + popup.ShowPair(pair)
	case last != "":
		return "Translate: off (" + popup.ShowPair(last) + ")"
	}
	return "Translate: off"
}

// switchTranslation is a click on the tray's Translate line: translation
// goes off, or on again for the pair it was last on for.
func (d *daemon) switchTranslation() {
	d.mu.Lock()
	if d.model.SwitchTranslation() {
		d.save()
	}
	d.mu.Unlock()
	d.setTray()
	d.redraw()
}

// nutsTranslator is nuts for the popup, where it is installed and nclip
// translates; nil elsewhere. It is looked for every time the popup comes
// up: nuts may have been installed or removed meanwhile.
func nutsTranslator() popup.Translator {
	if runtime.GOOS == "darwin" {
		return nil
	}
	if program := nutsProgram(); program != "" {
		return translator(program)
	}
	return nil
}

// copied records a copy. It reports whether the copy may stay on the
// clipboard when the program that made it is gone, which a desktop asks
// that takes a copy away with its program: a copy that is recorded, and no
// secret. A password manager takes its copy away on purpose.
//
// What says so is the entry as the history has it, not the copy: an entry
// takes the tags of an earlier one of the same content, #secret among them,
// so a password that was tagged by hand is a secret every time it is
// copied. A copy that could not be recorded does not stay.
func (d *daemon) copied(c platform.Copy) bool {
	// What nclip put on the clipboard itself is in the history already, or,
	// like the recovery words, must never get there.
	if c.Own || d.paused.Load() {
		return false
	}
	from := ""
	if c.App != "" {
		from = " from " + c.App
	}
	if c.TooLong {
		log.Printf("a text%s is over 1 MB and was not recorded", from)
		return false
	}
	for _, form := range c.LeftOut {
		log.Printf("a text%s was recorded without its %s, which is over %d MB", from, form, platform.RichLimit(store.MaxText)>>20)
	}
	cfg := app.LoadConfig(d.home)
	if c.App != "" && slices.Contains(cfg.Ignore, c.App) {
		return false // a program the settings say not to record
	}
	n := entry(c, cfg.Active, c.At)
	again := d.seen.again(n)
	defer func() { d.seen.done(time.Now()) }()
	if again {
		// The same copy a second time: it stays if the entry the first
		// one became may, as the history has that entry now.
		first, err := d.store.Get(d.seen.id)
		return d.seen.id != 0 && err == nil && !first.Secret()
	}
	d.seen.id = 0
	added, err := d.store.Add(n)
	if err != nil {
		log.Print("a copy was not recorded: ", err)
		return false
	}
	d.seen.id = added.ID
	go d.ahead(added) // the popup's lock is not the watcher's to wait for
	if n.Kind == store.Picture {
		select {
		case d.unread <- struct{}{}:
		default: // it is asked for already
		}
	}
	return !added.Secret()
}

// ahead has a new copy translated while translation is on, so that the
// popup has it when it comes up: the model sends a text to nuts in the
// background, and nothing else. The watcher goes on at once.
func (d *daemon) ahead(e store.Entry) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.model == nil || d.model.Pair == "" {
		return
	}
	if d.model.Translator == nil {
		d.model.Translator = nutsTranslator()
	}
	d.model.Ahead(e)
}

// reader has the text in pictures read whenever there is a picture to read.
// The reading is done by another run of this program, "nclipd --read", that
// gets the processor only when nothing else wants it: reading a
// picture is work, and neither copying nor anything else on the computer is
// to wait for it. That run reads one picture after the other and ends.
//
// Where nothing can read text, as on a Windows without a language for it or
// a Linux without Tesseract, that run ends at once and
// the pictures stay unread: kept from AIs, and pasted as a secret is. The
// log says so once per start, and the user is told once, ever. Nothing is
// tried over and over: the next run comes with the next picture copied,
// with the next time the popup opens, and with the next start, and it reads
// them all once the computer can.
func (d *daemon) reader() {
	told := false
	for range d.unread {
		err := readRun(true)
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

// readRun starts "nclipd --read" and waits for its end; idle, it gets the
// processor only when nothing else wants it.
func readRun(idle bool, picture ...string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	run := exec.Command(self, append([]string{"--read"}, picture...)...)
	if idle {
		background(run)
	}
	err = run.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == readNoReader {
		return app.ErrNoReader
	}
	return err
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

// menu is the tray icon's menu: the personas, where nuts is installed the
// line that turns translation off and on again, Settings, Pause and Quit.
func (d *daemon) menu() []platform.Item {
	cfg := app.LoadConfig(d.home)
	var items []platform.Item
	for _, p := range cfg.Personas {
		items = append(items, platform.Item{Text: p, Checked: p == cfg.Active, Choice: true, Do: func() { d.choose(p) }})
	}
	items = append(items, platform.Item{Line: true})
	state := app.LoadState(d.home)
	if says := translating(state.Translate, state.TranslateLast); says != "" {
		item := platform.Item{Text: says, Grey: runtime.GOOS == "darwin" || state.Translate+state.TranslateLast == ""}
		if !item.Grey {
			item.Do = d.switchTranslation
		}
		items = append(items, item)
	}
	return append(items,
		platform.Item{Text: "Settings…", Do: func() { d.call(true) }},
		platform.Item{Text: "Pause", Checked: d.paused.Load(), Do: func() {
			d.paused.Store(!d.paused.Load())
			d.setTray()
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
	d.setTray()
	d.redraw()
}

func (d *daemon) redraw() { d.ui.Invalidate() }

// save remembers the popup's view and persona, where its panel was left,
// and the languages it translates between; d.mu is held.
func (d *daemon) save() {
	view := "plain"
	if d.model.Columns {
		view = "columns"
	}
	state := app.LoadState(d.home) // what else is remembered there stays
	state.View, state.Persona, state.Translate, state.TranslateLast = view, d.model.Persona, d.model.Pair, d.model.Last
	state.Preview = app.Place{Moved: d.place.Moved, DX: d.place.Offset.X, DY: d.place.Offset.Y, Width: d.place.Size.X, Height: d.place.Size.Y}
	if err := app.SaveState(d.home, state); err != nil {
		log.Print("the popup's view was not remembered: ", err)
	}
}

// remember is called by the popup when its view, its persona or what it
// translates changed; d.mu is held.
func (d *daemon) remember() {
	d.save()
	if active := d.model.Active; active != "" && active != app.LoadConfig(d.home).Active {
		if err := app.SetActive(d.home, active); err != nil {
			log.Print("the persona was not changed: ", err)
		}
	}
	d.setTray()
}

// toggle brings the popup up, or takes it away if it is up: the hotkey was
// pressed or the tray icon clicked.
func (d *daemon) toggle() { d.call(false) }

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
// While the popup translates, Shift+Enter pastes a text's translation. One
// that nuts is still at is waited for, and pasted if the popup is still
// where it was, as with a picture's text below; the last Shift+Enter is the
// one that counts.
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
	var other func(store.Entry) (string, bool, error)
	if form == popup.PlainText && d.model.Translating() {
		other = func(e store.Entry) (string, bool, error) {
			if !d.model.Translates(e) {
				return "", false, nil
			}
			text, wait, err := d.model.Other(e)
			if wait != nil {
				return "", true, pendingError{wait}
			}
			return text, true, err
		}
	}
	now, out, err := clips(d.store, ids, form, other)
	d.noted(now)
	var unread unreadError
	var pending pendingError
	var untranslated popup.TranslateError
	switch {
	case errors.Is(err, store.ErrNotFound):
		d.model.Note = "This entry is no longer in the history."
	case errors.As(err, &untranslated):
		d.model.Note = untranslated.Note
	case errors.As(err, &pending):
		d.model.Note = translatingNote
		d.waits++
		go d.translateThenPaste(pending.wait, d.waits, asked{d.uses, d.model.Spot()}, ids, form)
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
		d.send(out, form)
	}
}

// readingNote is what the last row says while a picture is read for its
// text to be pasted.
const readingNote = "Reading the picture's text …"

// translatingNote is what the last row says while Shift+Enter waits for nuts.
const translatingNote = "Translating …"

// pendingError: the translation that Shift+Enter is to paste is not there
// yet. wait is closed when it is.
type pendingError struct{ wait <-chan struct{} }

func (pendingError) Error() string { return "the translation is not there yet" }

// translateThenPaste waits for a translation, and then does the paste that
// waited for it: if it is still the last that waited, and the popup still
// where it was, in the mode it was in, with the way it asked for. Turned
// off, another /nuts or a Ctrl+Tab meanwhile, and it pastes nothing.
func (d *daemon) translateThenPaste(wait <-chan struct{}, n int, was asked, ids []int64, form popup.Form) {
	<-wait
	d.mu.Lock()
	defer d.redraw() // after the lock is let go
	defer d.mu.Unlock()
	if n != d.waits {
		return // another Shift+Enter came, and pastes
	}
	if !d.shown || d.uses != was.uses || d.model.Spot() != was.spot {
		if d.model.Note == translatingNote {
			d.model.Note = ""
		}
		return
	}
	d.model.Note = ""
	d.paste(ids, form)
}

// asked is where the popup was when the text of a picture that is still
// being read was last asked for.
type asked struct {
	uses int
	spot popup.Spot
}

// readThenPaste has one picture read and then does the paste that waited
// for its text, if the popup is still where it was when that was asked.
func (d *daemon) readThenPaste(id int64, ids []int64, form popup.Form) {
	err := readRun(false, store.Number(id))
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
		d.model.Note = noReaderNote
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
