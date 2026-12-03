package main

import (
	"bytes"
	"errors"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/store"
)

func TestEcho(t *testing.T) {
	at := time.Date(2026, 12, 2, 19, 35, 40, 0, time.Local)
	snip := store.New{Kind: store.Picture, PNG: []byte("a snip")}
	text := store.New{Kind: store.Text, Content: "a snip"}
	var seen echo
	for i, c := range []struct {
		after time.Duration
		n     store.New
		again bool
	}{
		{0, snip, false},
		{180 * time.Millisecond, snip, true},  // the Snipping Tool's second write
		{300 * time.Millisecond, snip, true},  // and a third counts from the second
		{2 * time.Second, snip, false},        // the same picture copied again later
		{100 * time.Millisecond, text, false}, // something else, right away
		{100 * time.Millisecond, snip, false},
		{100 * time.Millisecond, text, false}, // only the copy just before counts
	} {
		at = at.Add(c.after)
		c.n.At = at
		if got := seen.again(c.n); got != c.again {
			t.Errorf("copy %d: again = %v", i, got)
		}
	}
}

func TestReadingPictures(t *testing.T) {
	s, err := store.Open(t.TempDir(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	shot := func(content string) store.Entry {
		e, err := s.Add(store.New{At: time.Now(), Kind: store.Picture, Copier: "wojtek", PNG: []byte(content), Width: 8, Height: 8})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	old, gone, bad, newest := shot("says: old"), shot("says: gone"), shot("unreadable"), shot("says: Größe")
	os.Remove(s.Path(gone))
	var order []string
	recognize := func(png []byte) (string, error) {
		order = append(order, string(png))
		text, ok := strings.CutPrefix(string(png), "says: ")
		if !ok {
			return "", errors.New("no picture")
		}
		return text, nil
	}

	// One picture, on demand: only that one is read.
	if err := read(s, old.ID, recognize); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(old.ID); !e.Read || e.Text != "old" || len(order) != 1 {
		t.Fatalf("one picture: %+v, read %v", e, order)
	}

	// The rest, the newest first; the one read already is not read again.
	if err := read(s, 0, recognize); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, " | ") != "says: old | says: Größe | unreadable" {
		t.Errorf("read in this order: %v", order)
	}
	for id, want := range map[int64]string{newest.ID: "Größe", bad.ID: "", gone.ID: "", old.ID: "old"} {
		if e, _ := s.Get(id); !e.Read || e.Text != want {
			t.Errorf("picture %d: read %v, text %q, want %q", id, e.Read, e.Text, want)
		}
	}
	// What went wrong is logged by number, and nothing of what was read.
	if out := logged.String(); !strings.Contains(out, "picture "+store.Number(bad.ID)+" was not read") ||
		!strings.Contains(out, "picture "+store.Number(gone.ID)+" was not read") || strings.Contains(out, "Größe") || strings.Contains(out, "old") {
		t.Errorf("the log: %q", out)
	}

	// Without a recognition nothing is noted as looked at: it may come later.
	later := shot("says: later")
	none := func([]byte) (string, error) { return "", platform.ErrNoReader }
	if err := read(s, 0, none); !errors.Is(err, platform.ErrNoReader) {
		t.Errorf("no recognition: %v", err)
	}
	if e, _ := s.Get(later.ID); e.Read {
		t.Error("a picture counts as looked at though nothing could read it")
	}
	// A text entry is no picture to read.
	note, _ := s.Add(store.New{At: time.Now(), Kind: store.Text, Copier: "wojtek", Content: "a note"})
	if err := read(s, note.ID, recognize); err != nil || len(order) != 3 {
		t.Errorf("a text entry: %v, read %v", err, order)
	}
}
