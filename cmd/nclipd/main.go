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
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/store"
)

func main() {
	home, err := app.Home()
	if err != nil {
		os.Exit(1)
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
		n.Kind, n.Content = store.Classify(c.Text, c.Marked), c.Text
	default:
		n.Kind, n.PNG, n.Width, n.Height = store.Picture, c.PNG, c.Width, c.Height
	}
	return n
}

// echo spots a copy that arrives twice. Some programs put the same thing on
// the clipboard a second time a moment later (the Snipping Tool does, with
// every snip); that is one copy, not two. Copying the same thing again by
// hand, however soon, takes longer than this and stays its own entry.
type echo struct {
	sum [sha256.Size]byte
	at  time.Time
}

const echoWithin = time.Second

func (e *echo) again(n store.New) bool {
	h := sha256.New()
	h.Write([]byte(n.Kind + "\x00" + n.Content + "\x00"))
	h.Write(n.PNG)
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	again := sum == e.sum && n.At.Sub(e.at) < echoWithin
	e.sum, e.at = sum, n.At
	return again
}

// How nclipd --read ends.
const (
	readDone     = 0
	readFailed   = 1
	readNoReader = 3 // Windows has no text recognition for a language of this computer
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
	case errors.Is(err, platform.ErrNoReader):
		log.Print("text in pictures is not read: ", err)
		return readNoReader
	case err != nil:
		log.Print("reading text in pictures: ", err)
		return readFailed
	}
	return readDone
}

// read reads the text in the pictures that were not looked at yet, the
// newest first, one at a time, and stores it; or in the one picture named.
// A picture that can't be read, its file gone or no picture at all, is noted
// as looked at, without text: it is not asked for again. What is written to
// the log names the picture by its number and never says what is in it.
func read(s *store.Store, only int64, recognize func(png []byte) (string, error)) error {
	for {
		e, found, err := s.Unread()
		if only != 0 {
			e, err = s.Get(only)
			found = err == nil && e.Kind == store.Picture
		}
		if err != nil || !found {
			return err
		}
		text := ""
		png, err := os.ReadFile(s.Path(e))
		if err == nil {
			text, err = recognize(png)
		}
		switch {
		case errors.Is(err, platform.ErrNoReader) || errors.Is(err, platform.ErrUnsupported):
			return err
		case err != nil:
			log.Printf("picture %s was not read: %v", store.Number(e.ID), err)
		}
		if _, err := s.SetText(e.ID, text); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if only != 0 {
			return nil
		}
	}
}
