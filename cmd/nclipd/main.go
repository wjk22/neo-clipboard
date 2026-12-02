// nclipd watches the clipboard and records every copy in the history. It has
// no window; what goes wrong is written to nclipd.log in the history's
// folder, never what was copied.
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
	defer s.Close()
	app.WriteDefaultConfig(home)
	log.Printf("nclipd %s watches the clipboard", app.Version)

	go func() {
		if n, err := s.Sweep(); err != nil {
			log.Print("sweeping pictures: ", err)
		} else if n > 0 {
			log.Printf("removed %d picture files that belonged to no entry", n)
		}
	}()

	err = platform.Watch(func(c platform.Copy) {
		// What nclip put on the clipboard itself is in the history already,
		// or, like the recovery words, must never get there.
		if c.Own {
			return
		}
		n := store.New{At: time.Now(), Copier: app.LoadConfig(home).Active, App: c.App, Title: c.Title, Secret: c.Marked}
		switch {
		case len(c.Files) > 0:
			n.Kind, n.Content = store.File, strings.Join(c.Files, "\n")
		case c.Text != "":
			n.Kind, n.Content = store.Classify(c.Text, c.Marked), c.Text
		default:
			n.Kind, n.PNG, n.Width, n.Height = store.Picture, c.PNG, c.Width, c.Height
		}
		if _, err := s.Add(n); err != nil {
			log.Print("a copy was not recorded: ", err)
		}
	})
	if err != nil {
		log.Fatal("watching the clipboard: ", err)
	}
}
