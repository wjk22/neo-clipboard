//go:build windows || (linux && cgo) || (darwin && cgo)

package main

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
	"github.com/wjk22/neo-clipboard/internal/ui"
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
	d.paused.Store(false)

	// A password that looks like none, tagged #secret by hand: every later
	// copy of it takes that tag, and does not stay.
	newest := func() store.Entry {
		all, err := s.Find(store.Filter{})
		if err != nil || len(all) == 0 {
			t.Fatal("no entries: ", err)
		}
		last := all[0]
		for _, e := range all {
			if e.ID > last.ID {
				last = e
			}
		}
		return last
	}
	if !copied(platform.Copy{Text: "sommer24", App: "kate"}) {
		t.Error("a short text nobody tagged may not stay")
	}
	if _, err := s.Tag(newest().ID, []string{store.SecretTag}); err != nil {
		t.Fatal(err)
	}
	if copied(platform.Copy{Text: "sommer24", App: "kate"}) {
		t.Error("a text that was tagged #secret by hand may stay when it is copied again")
	}
	if e := newest(); e.Content != "sommer24" || !e.Secret() || recorded() != 7 {
		t.Errorf("the second copy is %q, secret %v, of %d entries: it is to be an entry of its own with the tag of the first", e.Content, e.Secret(), recorded())
	}

	// A program that writes its copy twice: the second is no entry, and
	// stays if the entry of the first may, as the history has it by then.
	twice := func(c platform.Copy, between func()) (first, second bool) {
		c.At = time.Now()
		first = d.copied(c)
		if between != nil {
			between()
		}
		c.At = time.Now()
		return first, d.copied(c)
	}
	if first, second := twice(platform.Copy{Text: "written twice", App: "kate"}, nil); !first || !second || recorded() != 8 {
		t.Errorf("a copy written twice: stays %v and %v, %d entries, not 8", first, second, recorded())
	}
	first, second := twice(platform.Copy{Text: "herbst25", App: "kate"}, func() {
		if _, err := s.Tag(newest().ID, []string{store.SecretTag}); err != nil {
			t.Fatal(err)
		}
	})
	if !first || second || recorded() != 9 {
		t.Errorf("a copy tagged #secret before its second write: stays %v and %v, %d entries, not 9", first, second, recorded())
	}
	if first, second := twice(platform.Copy{Text: "sommer24", App: "kate"}, nil); first || second || recorded() != 10 {
		t.Errorf("a text tagged #secret earlier, written twice: stays %v and %v, %d entries, not 10", first, second, recorded())
	}

	// The same files and the same picture a moment later, now with a
	// password manager's mark: that is no second write of the same copy.
	// It is recorded, as a secret, and does not stay.
	for name, c := range map[string]platform.Copy{
		"files":     {Files: []string{"/home/wjk/keys.txt"}, App: "dolphin"},
		"a picture": {PNG: []byte("a picture of a password"), Width: 8, Height: 8, App: "spectacle"},
	} {
		before := recorded()
		c.At = time.Now()
		first := d.copied(c)
		c.At, c.Marked = time.Now(), true
		second := d.copied(c)
		e := newest()
		if !first || second || recorded() != before+2 || !e.Secret() {
			t.Errorf("%s, and the same marked right after: stays %v and %v, %d entries more, the newest secret %v", name, first, second, recorded()-before, e.Secret())
		}
		if got, err := s.Find(store.Filter{HideSecret: true}); err != nil || slices.ContainsFunc(got, func(o store.Entry) bool { return o.ID == e.ID }) {
			t.Errorf("%s marked right after the same unmarked: an AI finds the entry (%v)", name, err)
		}
	}

	// What could not be recorded does not stay, and its second write
	// neither: not on the word of the entry before it, either.
	if !copied(platform.Copy{Text: "recorded just before", App: "kate"}) {
		t.Error("an ordinary text may not stay")
	}
	huge := platform.Copy{Text: strings.Repeat("x", store.MaxText+1), App: "kate"}
	if first, second := twice(huge, nil); first || second || recorded() != 15 {
		t.Errorf("a text the history does not take: stays %v and %v, %d entries, not 15", first, second, recorded())
	}
	s.Close()
	if first, second := twice(platform.Copy{Text: "into a closed history", App: "kate"}, nil); first || second {
		t.Errorf("a copy that could not be recorded: stays %v and %v", first, second)
	}
}

// While translation is on, a text that is copied goes to nuts as it is
// recorded, and nothing else does: no picture, no files, no link, no
// secret, whether nclip finds it or a password manager marks it. With
// translation off nothing does. nuts here is the fake one, which writes
// down what it was given.
func TestWhatIsTranslatedAtCopy(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nuts, given := fakeNuts(t)
	arrived := make(chan struct{}, 16)
	d := &daemon{home: home, store: s, unread: make(chan struct{}, 1)}
	d.model = &popup.Model{Store: s, Now: time.Now, Translator: nuts, Arrived: func() { arrived <- struct{}{} }}
	at := time.Now()
	copied := func(c platform.Copy) {
		at = at.Add(time.Minute)
		c.At, c.App = at, "kate"
		d.copied(c)
	}
	settle := func() {
		// d.copied hands the entry over on a goroutine of its own.
		time.Sleep(300 * time.Millisecond)
	}

	copied(platform.Copy{Text: "Dzień dobry, translation is off"})
	settle()
	if got := given(); len(got) != 0 {
		t.Fatalf("with translation off nuts was given %q", got)
	}

	d.mu.Lock()
	d.model.Pair = "en:pl"
	d.mu.Unlock()
	copied(platform.Copy{PNG: []byte("a picture"), Width: 8, Height: 8})
	copied(platform.Copy{Files: []string{"/home/wjk/a.txt"}})
	copied(platform.Copy{Text: "https://example.com/"})
	copied(platform.Copy{Text: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"})
	copied(platform.Copy{Text: "hunter2", Marked: true})
	settle()
	copied(platform.Copy{Text: "Dzień dobry"})
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the text copied was not translated")
	}
	settle()
	if got := given(); !slices.Equal(got, []string{"en:pl|Dzień dobry"}) {
		t.Errorf("at copy nuts was given %q", got)
	}
}

// The tray's Translate line is a switch: off with the pair kept, on again
// for it. Before a pair was ever set it is grey; state.json, the tray and
// what is sent at copy agree, also for a watcher started anew.
func TestTheTraySwitchesTranslation(t *testing.T) {
	path := t.TempDir() // nuts is installed: there is a program of its name
	for _, name := range []string{"nuts", "nuts.exe"} {
		if err := os.WriteFile(filepath.Join(path, name), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", path)
	home := t.TempDir()
	s, err := store.Open(home, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nuts, given := fakeNuts(t)
	arrived := make(chan struct{}, 16)
	d := &daemon{home: home, store: s, unread: make(chan struct{}, 1), desk: &platform.Desk{}, ui: &ui.UI{Invalidate: func() {}}}
	start := func() {
		state := app.LoadState(home)
		d.mu.Lock() // a copy before may still be handed over
		d.model = &popup.Model{Store: s, Now: time.Now, Translator: nuts, Arrived: func() { arrived <- struct{}{} },
			Pair: state.Translate, Last: cmp.Or(state.TranslateLast, state.Translate)}
		d.mu.Unlock()
	}
	start()
	line := func() platform.Item {
		t.Helper()
		for _, item := range d.menu() {
			if strings.HasPrefix(item.Text, "Translate:") {
				return item
			}
		}
		t.Fatal("the menu has no Translate line")
		return platform.Item{}
	}
	at := time.Now()
	copied := func(text string) {
		at = at.Add(time.Minute)
		d.copied(platform.Copy{Text: text, At: at, App: "kate"})
		time.Sleep(300 * time.Millisecond) // d.copied hands the entry over on a goroutine of its own
	}

	if runtime.GOOS == "darwin" { // nclip doesn't translate on a Mac yet, whatever state.json says
		d.model.Pair, d.model.Last = "en:pl", "en:pl"
		d.save()
		if item := line(); item.Text != "Translate: not available on a Mac yet" || !item.Grey || item.Do != nil {
			t.Errorf("on a Mac: %+v", item)
		}
		return
	}
	if item := line(); item.Text != "Translate: off" || !item.Grey || item.Do != nil {
		t.Errorf("before a pair was set: %+v", item)
	}

	d.mu.Lock()
	d.model.SetQuery("/nuts en-pl")
	d.model.RunNuts()
	d.save()
	d.mu.Unlock()
	item := line()
	if item.Text != "Translate: en⇄pl" || item.Grey || item.Do == nil {
		t.Fatalf("on: %+v", item)
	}

	item.Do()
	if item = line(); item.Text != "Translate: off (en⇄pl)" || item.Grey || d.model.Pair != "" {
		t.Errorf("clicked once: %+v, pair %q", item, d.model.Pair)
	}
	if state := app.LoadState(home); state.Translate != "" || state.TranslateLast != "en:pl" {
		t.Errorf("state.json after the click: %+v", state)
	}
	copied("Dzień dobry, translation is off")
	if got := given(); len(got) != 0 {
		t.Errorf("switched off, nuts was given %q", got)
	}

	start() // a watcher started anew, translation off
	if item = line(); item.Text != "Translate: off (en⇄pl)" || d.model.Pair != "" || d.model.Last != "en:pl" {
		t.Errorf("after a restart: %+v, pair %q, last %q", item, d.model.Pair, d.model.Last)
	}

	item.Do()
	if item = line(); item.Text != "Translate: en⇄pl" || d.model.Pair != "en:pl" {
		t.Errorf("clicked again: %+v, pair %q", item, d.model.Pair)
	}
	copied("Dzień dobry")
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("switched on again, the text copied was not translated")
	}
	if got := given(); !slices.Equal(got, []string{"en:pl|Dzień dobry"}) {
		t.Errorf("switched on again, nuts was given %q", got)
	}

	start() // and anew while it is on
	if d.model.Pair != "en:pl" || line().Text != "Translate: en⇄pl" {
		t.Errorf("after a restart while on: pair %q", d.model.Pair)
	}
	d.mu.Lock()
	d.model.SetQuery("/nuts off")
	d.model.RunNuts()
	d.save()
	d.mu.Unlock()
	if item = line(); item.Text != "Translate: off (en⇄pl)" {
		t.Errorf("/nuts off: %+v", item)
	}
}

// /nuts en at copy: every text goes to nuts once, as "nuts en". One nuts
// finds in English already is shown so, and Shift+Enter pastes it as it is;
// the other one's translation.
func TestIntoOneLanguageAtCopy(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nuts, given := fakeNuts(t)
	arrived := make(chan struct{}, 16)
	d := &daemon{home: home, store: s, unread: make(chan struct{}, 1)}
	d.model = &popup.Model{Store: s, Now: time.Now, Translator: nuts, Pair: "en", Arrived: func() { arrived <- struct{}{} }}
	at := time.Now()
	for _, text := range []string{"Good morning", "Dzień dobry"} {
		at = at.Add(time.Minute)
		d.copied(platform.Copy{Text: text, At: at, App: "kate"})
		select {
		case <-arrived:
		case <-time.After(10 * time.Second):
			t.Fatalf("%q was not translated at copy", text)
		}
	}
	entries, err := s.Find(store.Filter{})
	if err != nil || len(entries) != 2 {
		t.Fatal(len(entries), err)
	}
	other := func(e store.Entry) (string, bool, error) {
		text, wait, err := d.model.Other(e)
		if wait != nil {
			<-wait
			text, _, err = d.model.Other(e)
		}
		return text, true, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range entries {
		shown, _ := d.model.Translation(e)
		_, clip, err := clips(s, []int64{e.ID}, popup.PlainText, other)
		switch e.Content {
		case "Good morning":
			if shown.Note != "already en" || err != nil || clip[0].Text != "Good morning" {
				t.Errorf("English: shown %+v, Shift+Enter %+v %v", shown, clip, err)
			}
		case "Dzień dobry":
			if shown.Way != "pl → en" || shown.Text != "[en] Dzień dobry" || err != nil || clip[0].Text != "[en] Dzień dobry" {
				t.Errorf("Polish: shown %+v, Shift+Enter %+v %v", shown, clip, err)
			}
		}
	}
	if got := given(); !slices.Equal(got, []string{"en|Good morning", "en|Dzień dobry"}) {
		t.Errorf("nuts was given %q, want each once", got)
	}
}
