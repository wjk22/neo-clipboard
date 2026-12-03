//go:build windows || (linux && cgo) || (darwin && cgo)

package main

import (
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// Where a desktop takes a copy off the clipboard with its program, nclipd
// puts back the ones the watcher says may stay: what it recorded, and no
// secret. A password manager that marks nothing takes its copy away on
// purpose, and so does Pause.
func TestWhatStaysOnTheClipboard(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := app.LoadConfig(home)
	cfg.Ignore = []string{"keepassxc"}
	if err := app.SaveConfig(home, cfg); err != nil {
		t.Fatal(err)
	}
	d := &daemon{home: home, store: s, unread: make(chan struct{}, 1)}
	at := time.Now()
	copied := func(c platform.Copy) bool {
		at = at.Add(time.Minute)
		c.At = at
		return d.copied(c)
	}
	recorded := func() int {
		all, err := s.Find(store.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}

	for name, c := range map[string]platform.Copy{
		"a text":    {Text: "Umsatz im dritten Quartal", App: "kate"},
		"a picture": {PNG: []byte("a picture"), Width: 8, Height: 8, App: "spectacle"},
		"files":     {Files: []string{"/home/wjk/a.txt"}, App: "dolphin"},
	} {
		if !copied(c) {
			t.Errorf("%s may not stay", name)
		}
	}
	if n := recorded(); n != 3 {
		t.Fatalf("%d entries recorded, not 3", n)
	}

	token := "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"
	for name, c := range map[string]platform.Copy{
		"a secret nclip finds":          {Text: token, App: "kate"},
		"what a password manager marks": {Text: "hunter2", Marked: true, App: "kate"},
		"a copy of a program to ignore": {Text: "from the password manager", App: "keepassxc"},
		"a text over the limit":         {TooLong: true, App: "kate"},
		"what nclip put there itself":   {Own: true},
	} {
		if copied(c) {
			t.Errorf("%s may stay", name)
		}
	}
	if n := recorded(); n != 5 {
		t.Errorf("%d entries recorded, not 5: the two secrets are entries, the other three are none", n)
	}

	d.paused.Store(true)
	if copied(platform.Copy{Text: "while paused", App: "kate"}) {
		t.Error("a copy made while nclip is paused may stay")
	}
	if n := recorded(); n != 5 {
		t.Errorf("%d entries recorded, not 5: a copy made while nclip is paused is none", n)
	}
}
