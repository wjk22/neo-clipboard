// nclipd watches the clipboard and records every copy in the history. It
// has an icon in the tray, and a hotkey brings up its popup: the history to
// search and to paste from. What goes wrong is written to nclipd.log in the
// history's folder, never what was copied.
//
// Started as "nclipd --read", it is no watcher: it reads the text in the
// pictures that were not looked at yet, stores it, and ends. The watcher
// starts itself this way whenever a picture was stored.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

func main() {
	home, err := app.Home()
	if err != nil {
		os.Exit(1)
	}
	if asked, err := platform.Setup(os.Args[1:]); asked {
		if err != nil {
			fmt.Fprintln(os.Stderr, "nclipd:", err)
			os.Exit(1)
		}
		return
	}
	logName := filepath.Join(home, "nclipd.log")
	if len(os.Args) > 1 && os.Args[1] == "--read" {
		if f, err := os.OpenFile(logName, os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			log.SetOutput(f)
		}
		os.Exit(reading(home, os.Args[2:]))
	}
	// One watcher per history.
	id := sha256.Sum256([]byte(strings.ToLower(home)))
	if !platform.Single("nclipd-" + hex.EncodeToString(id[:8])) {
		return
	}
	os.MkdirAll(home, 0o700)
	if info, err := os.Stat(logName); err == nil && info.Size() > 1<<20 {
		os.Remove(logName) // start over rather than grow without end
	}
	if f, err := os.OpenFile(logName, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
		log.SetOutput(f)
	}
	s, err := app.OpenStore(home)
	if err != nil {
		log.Fatal(err)
	}
	app.WriteDefaultConfig(home)
	log.Printf("nclipd %s watches the clipboard", app.Version)

	go func() {
		if n, err := s.Sweep(); err != nil {
			log.Print("sweeping pictures: ", err)
		} else if n > 0 {
			log.Printf("removed %d picture files that belonged to no entry", n)
		}
	}()

	go keep(home, s)

	err = run(home, s)
	s.Close()
	if err != nil {
		log.Fatal("nclipd stops: ", err)
	}
	log.Print("nclipd was quit")
}

// entry makes a history entry of a copy.
func entry(c platform.Copy, copier string, at time.Time) store.New {
	n := store.New{At: at, Copier: copier, App: c.App, Title: c.Title, Secret: c.Marked}
	switch {
	case len(c.Files) > 0:
		n.Kind, n.Content = store.File, strings.Join(c.Files, "\n")
	case c.Text != "":
		n.Kind, n.Content, n.HTML, n.RTF = store.Classify(c.Text, c.Marked), c.Text, c.HTML, c.RTF
	default:
		n.Kind, n.PNG, n.Width, n.Height = store.Picture, c.PNG, c.Width, c.Height
	}
	return n
}

// echo spots a copy that arrives twice. Some programs put the same thing on
// the clipboard a second time a moment later (the Snipping Tool does, with
// every snip); that is one copy, not two. Copying the same thing again by
// hand, however soon, takes longer than this and stays its own entry.
//
// The moment is counted from when nclip was done with the first: a large
// picture can take it a second or two on a busy computer, and the second
// write waits in line all that time.
//
// The same thing marked as a secret is another copy than the same thing
// unmarked: a file or a picture that comes again a moment later with a
// password manager's mark is recorded, as the secret it now is.
type echo struct {
	sum   [sha256.Size]byte
	until time.Time // the same again before this is the same copy
	id    int64     // the entry the copy became; 0 if it became none
}

const echoWithin = time.Second

// again reports whether a copy is the one before it, arriving twice.
func (e *echo) again(n store.New) bool {
	h := sha256.New()
	marked := byte(0)
	if n.Secret {
		marked = 1
	}
	h.Write([]byte(n.Kind + "\x00" + n.Content + "\x00"))
	h.Write([]byte{marked})
	h.Write(n.PNG)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	again := sum == e.sum && n.At.Before(e.until)
	e.sum = sum
	return again
}

// done notes when nclip was done with the copy last asked about.
func (e *echo) done(at time.Time) { e.until = at.Add(echoWithin) }

// How nclipd --read ends.
const (
	readDone     = 0
	readFailed   = 1
	readNoReader = 3 // nothing on this computer reads text in pictures: see platform.ErrNoReader
)

// reading is nclipd --read, and nclipd --read <number> for one picture.
func reading(home string, args []string) int {
	var only int64
	if len(args) > 0 {
		var err error
		if only, err = strconv.ParseInt(args[0], 16, 64); err != nil || only < 1 {
			return readFailed
		}
	}
	s, err := app.OpenStore(home)
	if err != nil {
		log.Print("reading text in pictures: ", err)
		return readFailed
	}
	defer s.Close()
	switch err := read(s, only, platform.ReadText); {
	case errors.Is(err, app.ErrNoReader):
		return readNoReader // the watcher says so, once
	case err != nil:
		log.Print("reading text in pictures: ", err)
		return readFailed
	}
	return readDone
}

// read reads the text in the pictures that were not looked at yet, the
// newest first, one at a time, each once, and stores it; or in the one
// picture named. A picture that can't be read stays as it is, not looked
// at, and this run goes on to the older ones: the next run tries it again,
// and until one reads it, it is kept from AIs. What is written to the log
// names the picture by its number and never says what is in it.
//
// On a computer where Windows has no text recognition for any language, no
// picture can be read, and the run ends at the first one with ErrNoReader:
// the pictures stay as they are, and a later run reads them once Windows has
// a language. For the one picture named, an error says that it was not read.
func read(s *store.Store, only int64, recognize func(png []byte) (string, error)) error {
	for before := int64(0); ; {
		e, found, err := s.Unread(before)
		if only != 0 {
			e, err = s.Get(only)
			found = err == nil && e.Kind == store.Picture && !e.Read
			if errors.Is(err, store.ErrNotFound) {
				err = nil // deleted meanwhile, or never there
			}
		}
		if err != nil {
			return err
		}
		if !found {
			return nil
		}
		_, err = app.ReadPicture(s, e, recognize)
		switch {
		case errors.Is(err, app.ErrNoReader), errors.Is(err, platform.ErrUnsupported):
			return err
		case errors.Is(err, store.ErrNotFound): // deleted meanwhile
		case err != nil && only != 0:
			return fmt.Errorf("picture %s was not read: %w", store.Number(e.ID), err)
		case err != nil:
			log.Printf("picture %s was not read, and is tried again later: %v", store.Number(e.ID), err)
			before = e.ID // on to the older ones
		}
		if only != 0 {
			return nil
		}
	}
}

// errNoText: the text of something was asked for that has none: a picture
// in which nothing is written.
var errNoText = errors.New("there is no text in this picture")

// unreadError: the text of a picture was asked for that nobody has read
// yet. It is read first.
type unreadError struct{ id int64 }

func (e unreadError) Error() string {
	return "picture " + store.Number(e.id) + " was not read yet"
}

// breaks is a line break with the spaces around it, and the empty lines
// behind it.
var breaks = regexp.MustCompile(`\s*[\r\n]\s*`)

// oneLine is a text on one line: every line break, with the spaces around
// it, is one space, and there is none at the ends.
func oneLine(text string) string {
	return strings.TrimSpace(breaks.ReplaceAllString(text, " "))
}

// onto says what Enter puts on the clipboard for an entry; what Shift+Enter
// puts there, the text of it: of a picture what is written in it, of a
// piece of a table or a document its plain text alone; and what Ctrl+Enter
// puts there, that text on one line, which of files is their paths.
//
// It goes by the entry as the history has it now, which it returns, and not
// as the popup read it when it came up: a picture may have been read since
// and found to hold a secret, or the entry was tagged. A secret goes onto
// the clipboard kept out of other clipboard histories. So does a picture
// that was not looked at yet: what is written in it is not known, and it
// may be one.
//
// While the popup translates, other gives Shift+Enter the other version of
// a text, its translation, and reports whether it has one for the entry;
// it is nil otherwise.
func onto(s *store.Store, id int64, form popup.Form, other func(store.Entry) (string, bool, error)) (store.Entry, platform.Clip, error) {
	e, err := s.Get(id)
	if err != nil {
		return e, platform.Clip{}, err
	}
	written := form != popup.Whole
	clip := platform.Clip{Private: e.Secret() || e.Kind == store.Picture && !e.Read}
	if other != nil {
		if text, has, err := other(e); has {
			// With the line ends of the system, which every program there takes.
			clip.Text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", platform.LineEnd)
			return e, clip, err
		}
	}
	switch {
	case e.Kind == store.Picture && written && e.Text == "":
		return e, clip, errNoText
	case e.Kind == store.Picture && written:
		// With the line ends of the system, which every program there takes.
		clip.Text = strings.ReplaceAll(e.Text, "\n", platform.LineEnd)
	case e.Kind == store.Picture:
		if clip.PNG, err = os.ReadFile(s.Path(e)); err != nil {
			return e, clip, err
		}
	case e.Kind == store.File && form == popup.OneLine:
		clip.Text = e.Content
	case e.Kind == store.File:
		clip.Files = strings.Split(e.Content, "\n")
	case written:
		clip.Text = e.Content
	default:
		// A piece of a table or a document goes back as it came: with its
		// HTML and RTF, for the programs that make a table of them again.
		clip.Text = e.Content
		if clip.HTML, clip.RTF, err = s.Rich(e.ID); err != nil {
			return e, clip, err
		}
	}
	if form == popup.OneLine {
		clip.Text = oneLine(clip.Text)
	}
	return e, clip, nil
}

// clips says what is pasted for several entries, in their order: what onto
// says for each, as few times as it takes. Texts that follow each other are
// one paste, each on a line of its own, or with Ctrl+Enter all on one line;
// they go as plain text, since two tables are not one. Files that follow
// each other are one paste of all of them. A picture is a paste of its own.
// What is pasted in one go is kept out of other clipboard histories if a
// part of it is.
//
// An entry that is no longer in the history is passed over, and so is, among
// several, a picture without text whose text was asked for. A picture that
// was not read yet stops it all with an unreadError: its text is not known.
// The entries are returned as the history has them now.
func clips(s *store.Store, ids []int64, form popup.Form, other func(store.Entry) (string, bool, error)) (now []store.Entry, out []platform.Clip, err error) {
	var missing error = store.ErrNotFound
	for _, id := range ids {
		e, clip, err := onto(s, id, form, other)
		switch {
		case errors.Is(err, store.ErrNotFound):
			continue
		case errors.Is(err, errNoText) && !e.Read:
			return append(now, e), nil, unreadError{e.ID}
		case errors.Is(err, errNoText):
			now, missing = append(now, e), err
			continue
		case err != nil:
			return append(now, e), nil, err
		}
		now = append(now, e)
		last := len(out) - 1
		text := func(c platform.Clip) bool { return c.PNG == nil && c.Files == nil }
		switch {
		case last >= 0 && text(clip) && text(out[last]):
			between := platform.LineEnd
			switch {
			case form == popup.OneLine:
				between = " "
			case strings.HasSuffix(out[last].Text, "\n"):
				between = ""
			}
			out[last].Text += between + clip.Text
			out[last].HTML, out[last].RTF = nil, nil
			out[last].Private = out[last].Private || clip.Private
		case last >= 0 && clip.Files != nil && out[last].Files != nil:
			out[last].Files = append(out[last].Files, clip.Files...)
			out[last].Private = out[last].Private || clip.Private
		default:
			out = append(out, clip)
		}
	}
	if len(out) == 0 {
		return now, nil, missing
	}
	return now, out, nil
}

// keep deletes the entries that are older than config.json keeps them,
// once an hour: a number of days that was just set, perhaps mistyped, can
// be set right before it counts. Without such a number everything is kept.
func keep(home string, s *store.Store) {
	for {
		if days := app.LoadConfig(home).KeepDays; days > 0 {
			if n, err := s.Expire(time.Now().AddDate(0, 0, -days)); err != nil {
				log.Print("deleting old entries: ", err)
			} else if n > 0 {
				log.Printf("deleted %d entries that were older than %d days", n, days)
			}
		}
		time.Sleep(time.Hour)
	}
}
