//go:build linux && cgo

package main

import (
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
	"github.com/wjk22/neo-clipboard/internal/ui"
)

// On Plasma a paste waits in the daemon for the keys to be let go, and
// touches no clipboard until then: what it is to paste can be looked at.

// A Shift+Enter that waits for nuts pastes what it was pressed for, or
// nothing: turned off from the tray, another /nuts or a Ctrl+Tab while it
// waits, and nothing is pasted when the translation comes.
func TestAWaitingShiftEnterKeepsItsIntent(t *testing.T) {
	home := t.TempDir()
	s, err := store.Open(home, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	nuts, _ := fakeNuts(t)
	if _, err := s.Add(store.New{Kind: store.Text, Content: "Good morning", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name   string
		change func(d *daemon)
		pasted string
	}{
		{"nothing meanwhile", func(*daemon) {}, "[pl] Good morning"},
		{"the tray", (*daemon).switchTranslation, ""},
		{"/nuts en", func(d *daemon) {
			d.mu.Lock()
			d.model.SetQuery("/nuts en")
			d.model.RunNuts()
			d.mu.Unlock()
		}, ""},
		{"Ctrl+Tab", func(d *daemon) {
			d.mu.Lock()
			d.model.Flip()
			d.mu.Unlock()
		}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			gate, reached := make(chan struct{}), make(chan struct{}, 4)
			redrawn := make(chan struct{}, 16)
			d := &daemon{home: t.TempDir(), store: s, unread: make(chan struct{}, 1), desk: &platform.Desk{},
				ui: &ui.UI{Invalidate: func() { redrawn <- struct{}{} }}}
			d.model = &popup.Model{Store: s, Now: time.Now, Translator: func(how, text string) (string, popup.Way, error) {
				reached <- struct{}{}
				<-gate
				return nuts(how, text)
			}}
			d.mu.Lock()
			d.model.Open(nil)
			d.model.SetQuery("/nuts en-pl")
			d.model.RunNuts()
			d.shown = true
			e, _ := d.model.Current()
			d.paste([]int64{e.ID}, popup.PlainText)
			note := d.model.Note
			d.mu.Unlock()
			if note != translatingNote {
				t.Fatalf("Shift+Enter did not wait: %q", note)
			}
			<-reached // nuts is at it, and held
			c.change(d)
			for len(redrawn) > 0 {
				<-redrawn
			}
			close(gate)
			select {
			case <-redrawn: // the waiting paste is done
			case <-time.After(10 * time.Second):
				t.Fatal("the waiting Shift+Enter never ended")
			}
			time.Sleep(300 * time.Millisecond) // and nothing else waits and pastes after it
			d.mu.Lock()
			out, pasting := d.out, d.pasting
			d.mu.Unlock()
			switch {
			case c.pasted == "" && (pasting || out != nil):
				t.Errorf("pasted %+v", out)
			case c.pasted != "" && (len(out) != 1 || out[0].Text != c.pasted):
				t.Errorf("pasted %+v, want %q", out, c.pasted)
			}
		})
	}
}
