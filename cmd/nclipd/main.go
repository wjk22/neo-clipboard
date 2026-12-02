// nclipd watches the clipboard and records every copy in the history. It
// has an icon in the tray, and a hotkey brings up its popup: the history to
// search and to paste from. What goes wrong is written to nclipd.log in the
// history's folder, never what was copied.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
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
	// One watcher per history.
	id := sha256.Sum256([]byte(strings.ToLower(home)))
	if !platform.Single("nclipd-" + hex.EncodeToString(id[:8])) {
		return
	}
	os.MkdirAll(home, 0o700)
	logName := filepath.Join(home, "nclipd.log")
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
