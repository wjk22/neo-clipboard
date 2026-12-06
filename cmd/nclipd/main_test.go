package main

import (
	"bytes"
	"errors"
	"log"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

func TestEcho(t *testing.T) {
	at := time.Date(2026, 12, 2, 19, 35, 40, 0, time.Local)
	snip := store.New{Kind: store.Picture, PNG: []byte("a snip")}
	text := store.New{Kind: store.Text, Content: "a snip"}
	large := store.New{Kind: store.Picture, PNG: []byte("a large picture")}
	marked, files := snip, store.New{Kind: store.File, Content: "/home/wjk/keys.txt"}
	marked.Secret = true
	markedFiles := files
	markedFiles.Secret = true
	var seen echo
	for i, c := range []struct {
		after time.Duration // since nclip was done with the copy before
		n     store.New
		took  time.Duration // how long nclip is busy with this one
		again bool
	}{
		{0, snip, 0, false},
		{180 * time.Millisecond, snip, 0, true},  // the Snipping Tool's second write
		{300 * time.Millisecond, snip, 0, true},  // and a third counts from the second
		{2 * time.Second, snip, 0, false},        // the same picture copied again later
		{100 * time.Millisecond, text, 0, false}, // something else, right away
		{100 * time.Millisecond, snip, 0, false},
		{100 * time.Millisecond, text, 0, false}, // only the copy just before counts
		// A large picture on a busy computer: its second write waited in
		// line while the first was stored, and is still the same copy.
		{5 * time.Second, large, 2500 * time.Millisecond, false},
		{120 * time.Millisecond, large, 2500 * time.Millisecond, true},
		{3 * time.Second, large, 0, false}, // copied again by hand
		// The same again with a password manager's mark is no second
		// write of the same copy, and neither is the mark going away.
		{100 * time.Millisecond, snip, 0, false},
		{100 * time.Millisecond, marked, 0, false},
		{100 * time.Millisecond, marked, 0, true},
		{100 * time.Millisecond, snip, 0, false},
		{100 * time.Millisecond, files, 0, false},
		{100 * time.Millisecond, markedFiles, 0, false},
		{100 * time.Millisecond, markedFiles, 0, true},
	} {
		at = at.Add(c.after)
		c.n.At = at
		if got := seen.again(c.n); got != c.again {
			t.Errorf("copy %d: again = %v", i, got)
		}
		at = at.Add(c.took)
		seen.done(at)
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
	old, gone, bad, blank, newest := shot("says: old"), shot("says: gone"), shot("unreadable"), shot("says: "), shot("says: Größe")
	os.Remove(s.Path(gone))
	var order []string
	works := true
	recognize := func(png []byte) (string, error) {
		order = append(order, string(png))
		text, ok := strings.CutPrefix(string(png), "says: ")
		if !ok && !works {
			return "", errors.New("Windows says no")
		}
		return text, nil
	}
	works = false

	// One picture, on demand: only that one is read.
	if err := read(s, old.ID, recognize); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(old.ID); !e.Read || e.Text != "old" || len(order) != 1 {
		t.Fatalf("one picture: %+v, read %v", e, order)
	}
	// One that can't be read, on demand: that is said, and it stays unread.
	if err := read(s, bad.ID, recognize); err == nil || !strings.Contains(err.Error(), "picture "+store.Number(bad.ID)+" was not read") {
		t.Errorf("one picture that can't be read: %v", err)
	}
	order = order[:1]

	// The rest, the newest first, each once; the one read already is not
	// read again.
	if err := read(s, 0, recognize); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, " | ") != "says: old | says: Größe | says:  | unreadable" {
		t.Errorf("read in this order: %v", order)
	}
	// A picture in which nothing is written was looked at, and has no text;
	// so was one whose file is gone, which nobody can read any more. One
	// that Windows failed on was not looked at: that is not the same, and
	// an AI's list does not have it.
	for id, want := range map[int64]struct {
		read bool
		text string
	}{newest.ID: {true, "Größe"}, blank.ID: {true, ""}, old.ID: {true, "old"}, bad.ID: {false, ""}, gone.ID: {true, ""}} {
		if e, _ := s.Get(id); e.Read != want.read || e.Text != want.text {
			t.Errorf("picture %d: read %v, text %q, want %v", id, e.Read, e.Text, want)
		}
	}
	forAIs, _ := s.Find(store.Filter{HideSecret: true, HideUnread: true})
	if len(forAIs) != 4 {
		t.Errorf("an AI's list has %d of the five pictures, want all but the one Windows failed on", len(forAIs))
	}
	// What went wrong is logged by number, and nothing of what was read.
	if out := logged.String(); strings.Count(out, "picture "+store.Number(bad.ID)+" was not read") != 1 ||
		strings.Contains(out, "Größe") || strings.Contains(out, "old") {
		t.Errorf("the log: %q", out)
	}

	// The next run tries again what was not read, and now Windows reads it.
	works, order = true, nil
	if err := read(s, 0, recognize); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(bad.ID); !e.Read || strings.Join(order, " | ") != "unreadable" {
		t.Errorf("tried again: read %v, asked for %v", e.Read, order)
	}

	// A computer where Windows has no text recognition for any language can
	// read no picture. There the pictures stay as they are, not looked at
	// and so kept from AIs, and the run says why and ends at the first one:
	// it does not go on to the others, which it could not read either.
	later, one := shot("says: later"), shot("says: one more")
	asked := 0
	none := func([]byte) (string, error) { asked++; return "", platform.ErrNoReader }
	if err := read(s, 0, none); !errors.Is(err, platform.ErrNoReader) || asked != 1 {
		t.Errorf("no recognition: %v, asked %d times for two pictures", err, asked)
	}
	if err := read(s, one.ID, none); !errors.Is(err, platform.ErrNoReader) {
		t.Errorf("no recognition, one picture: %v", err)
	}
	for _, id := range []int64{later.ID, one.ID} {
		if e, _ := s.Get(id); e.Read || e.Text != "" {
			t.Errorf("without any recognition a picture is %+v", e)
		}
	}
	if forAIs, _ := s.Find(store.Filter{HideSecret: true, HideUnread: true}); len(forAIs) != 5 {
		t.Errorf("an AI's list has %d pictures, want the five that were read and not the two that wait", len(forAIs))
	}
	// Once Windows has a language, the next run reads them.
	works, order = true, nil
	if err := read(s, 0, recognize); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Get(later.ID); !e.Read || e.Text != "later" || strings.Join(order, " | ") != "says: one more | says: later" {
		t.Errorf("read once there is a language: %+v, asked for %v", e, order)
	}
	// A text entry is no picture to read, and an entry that is gone neither.
	note, _ := s.Add(store.New{At: time.Now(), Kind: store.Text, Copier: "wojtek", Content: "a note"})
	order = nil
	if err := read(s, note.ID, recognize); err != nil || len(order) != 0 {
		t.Errorf("a text entry: %v, read %v", err, order)
	}
	if err := read(s, 999, recognize); err != nil || len(order) != 0 {
		t.Errorf("no such entry: %v, read %v", err, order)
	}
}

func TestWhatGoesOntoTheClipboard(t *testing.T) {
	s, err := store.Open(t.TempDir(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	add := func(n store.New) store.Entry {
		n.At, n.Copier = time.Now(), "wojtek"
		if n.Kind == "" {
			n.Kind = store.Classify(n.Content, n.Secret)
		}
		e, err := s.Add(n)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	note := add(store.New{Content: "a note"})
	token := add(store.New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"})
	files := add(store.New{Kind: store.File, Content: "C:\\a.txt\nC:\\b.txt"})
	shot := add(store.New{Kind: store.Picture, PNG: []byte("a login"), Width: 8, Height: 8})

	if _, clip, err := onto(s, note.ID, popup.Whole, nil); err != nil || clip.Text != "a note" || clip.Private {
		t.Errorf("a text: %+v %v", clip, err)
	}
	if _, clip, err := onto(s, note.ID, popup.PlainText, nil); err != nil || clip.Text != "a note" || clip.Private {
		t.Errorf("a text with Shift: %+v %v", clip, err)
	}
	if _, clip, err := onto(s, note.ID, popup.Whole, nil); clip.HTML != nil || clip.RTF != nil {
		t.Errorf("a plain text has other forms: %+v %v", clip, err)
	}
	// A piece of a table goes back with its HTML and RTF on Enter, and as
	// its plain text alone on Shift+Enter.
	table := add(store.New{Content: "a\tb", HTML: []byte("<table>"), RTF: []byte(`{\rtf1}`)})
	if _, clip, err := onto(s, table.ID, popup.Whole, nil); err != nil || clip.Text != "a\tb" || string(clip.HTML) != "<table>" || string(clip.RTF) != `{\rtf1}` || clip.Private {
		t.Errorf("a table: %+v %v", clip, err)
	}
	if _, clip, err := onto(s, table.ID, popup.PlainText, nil); err != nil || clip.Text != "a\tb" || clip.HTML != nil || clip.RTF != nil {
		t.Errorf("a table with Shift: %+v %v", clip, err)
	}
	if _, clip, err := onto(s, token.ID, popup.Whole, nil); err != nil || !clip.Private || !strings.HasPrefix(clip.Text, "ghp_") {
		t.Errorf("a secret: private %v, %v", clip.Private, err)
	}
	if _, clip, err := onto(s, files.ID, popup.Whole, nil); err != nil || len(clip.Files) != 2 || clip.Private {
		t.Errorf("files: %+v %v", clip, err)
	}

	// The popup came up while the picture was not read yet. Nobody knows
	// what is written in it, so it goes onto the clipboard as a secret
	// would, kept out of other clipboard histories.
	listed, _ := s.Get(shot.ID) // as the popup's list has it
	if _, clip, err := onto(s, listed.ID, popup.Whole, nil); err != nil || string(clip.PNG) != "a login" || !clip.Private {
		t.Errorf("a picture not read yet: private %v, %v", clip.Private, err)
	}
	// Its text was asked for, and there is none yet to give.
	if e, _, err := onto(s, listed.ID, popup.PlainText, nil); !errors.Is(err, errNoText) || e.Read {
		t.Errorf("the text of a picture not read yet: %+v %v", e, err)
	}

	// With the popup still up, the reading finds a password in it. Enter on
	// the entry the list still has as an ordinary picture pastes it as the
	// secret it is now, and the popup gets the entry as it is now.
	if _, err := s.SetText(shot.ID, "Login\npassword: "+"Sommer2026!x"); err != nil {
		t.Fatal(err)
	}
	if listed.Secret() || listed.Read {
		t.Fatal("the list's entry changed by itself")
	}
	now, clip, err := onto(s, listed.ID, popup.Whole, nil)
	if err != nil || !clip.Private || !now.Secret() || !now.Read || string(clip.PNG) != "a login" {
		t.Errorf("Enter after the picture became a secret: private %v, entry %+v, %v", clip.Private, now, err)
	}
	now, clip, err = onto(s, listed.ID, popup.PlainText, nil)
	if err != nil || !clip.Private || !now.Secret() || clip.Text != "Login"+platform.LineEnd+"password: "+"Sommer2026!x" || clip.PNG != nil {
		t.Errorf("Shift+Enter after the picture became a secret: private %v, %q, %v", clip.Private, clip.Text, err)
	}

	// A picture that was read and is no secret is pasted as any other copy.
	plain := add(store.New{Kind: store.Picture, PNG: []byte("a chart"), Width: 8, Height: 8})
	s.SetText(plain.ID, "Umsatz\n2026")
	if _, clip, err := onto(s, plain.ID, popup.Whole, nil); err != nil || clip.Private || string(clip.PNG) != "a chart" {
		t.Errorf("a picture that was read: private %v, %v", clip.Private, err)
	}
	if _, clip, err := onto(s, plain.ID, popup.PlainText, nil); err != nil || clip.Private || clip.Text != "Umsatz"+platform.LineEnd+"2026" {
		t.Errorf("its text: %+v %v", clip, err)
	}
	// One in which nothing is written has no text to paste, and says so.
	empty := add(store.New{Kind: store.Picture, PNG: []byte("a photo"), Width: 8, Height: 8})
	s.SetText(empty.ID, "")
	if e, _, err := onto(s, empty.ID, popup.PlainText, nil); !errors.Is(err, errNoText) || !e.Read {
		t.Errorf("the text of a picture without any: %+v %v", e, err)
	}
	// An entry someone tagged #secret while the popup was up is one now.
	if _, err := s.Tag(note.ID, []string{"secret"}); err != nil {
		t.Fatal(err)
	}
	if _, clip, err := onto(s, note.ID, popup.Whole, nil); err != nil || !clip.Private {
		t.Errorf("a text tagged meanwhile: private %v, %v", clip.Private, err)
	}
	// And one that was deleted meanwhile is not pasted.
	s.Delete(note.ID)
	if _, _, err := onto(s, note.ID, popup.Whole, nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an entry deleted meanwhile: %v", err)
	}
}

func TestOneLine(t *testing.T) {
	for text, want := range map[string]string{
		"one":                             "one",
		"  one  \r\n   two\n\n\nthree \n": "one two three",
		"a  b\tc":                         "a  b\tc", // the spaces inside a line are the line's
		"\r\n":                            "",
		"old Mac\rline ends":              "old Mac line ends",
	} {
		if got := oneLine(text); got != want {
			t.Errorf("%q on one line is %q, want %q", text, got, want)
		}
	}
}

func TestSeveralEntriesOntoTheClipboard(t *testing.T) {
	s, err := store.Open(t.TempDir(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	add := func(n store.New) int64 {
		n.At, n.Copier = time.Now(), "wojtek"
		if n.Kind == "" {
			n.Kind = store.Classify(n.Content, n.Secret)
		}
		e, err := s.Add(n)
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	first := add(store.New{Content: "first"})
	lines := add(store.New{Content: "  three\r\n  lines \r\nof it\r\n"})
	table := add(store.New{Content: "a\tb", HTML: []byte("<table>")})
	token := add(store.New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"})
	files := add(store.New{Kind: store.File, Content: "C:\\a.txt\nC:\\b.txt"})
	more := add(store.New{Kind: store.File, Content: "C:\\c.txt"})
	chart := add(store.New{Kind: store.Picture, PNG: []byte("a chart"), Width: 8, Height: 8})
	s.SetText(chart, "Umsatz\n2026")
	photo := add(store.New{Kind: store.Picture, PNG: []byte("a photo"), Width: 8, Height: 8})
	s.SetText(photo, "")
	unread := add(store.New{Kind: store.Picture, PNG: []byte("a login"), Width: 8, Height: 8})

	texts := func(cs []platform.Clip) (out []string) {
		for _, c := range cs {
			switch {
			case c.PNG != nil:
				out = append(out, "picture "+string(c.PNG))
			case c.Files != nil:
				out = append(out, "files "+strings.Join(c.Files, " "))
			default:
				out = append(out, c.Text)
			}
		}
		return out
	}
	// One entry is what onto says of it, its other forms included.
	if _, got, err := clips(s, []int64{table}, popup.Whole, nil); err != nil || len(got) != 1 || string(got[0].HTML) != "<table>" {
		t.Errorf("one table: %+v %v", got, err)
	}
	// Texts in the order they were marked in are one paste, a line each,
	// and plain: two tables are not one.
	now, got, err := clips(s, []int64{table, first, lines, first}, popup.Whole, nil)
	if want := []string{"a\tb" + platform.LineEnd + "first" + platform.LineEnd + "  three\r\n  lines \r\nof it\r\nfirst"}; err != nil || !reflect.DeepEqual(texts(got), want) || got[0].HTML != nil || got[0].Private || len(now) != 4 {
		t.Errorf("four texts: %q %+v %v", texts(got), got, err)
	}
	// With Ctrl+Enter each is on one line, and so are all of them.
	if _, got, err := clips(s, []int64{lines}, popup.OneLine, nil); err != nil || !reflect.DeepEqual(texts(got), []string{"three lines of it"}) {
		t.Errorf("three lines on one: %q %v", texts(got), err)
	}
	if _, got, err := clips(s, []int64{lines, table, chart, files}, popup.OneLine, nil); err != nil || !reflect.DeepEqual(texts(got), []string{"three lines of it a\tb Umsatz 2026 C:\\a.txt C:\\b.txt"}) {
		t.Errorf("four entries on one line: %q %v", texts(got), err)
	}
	// A secret among them keeps the whole paste out of other histories.
	if _, got, err := clips(s, []int64{first, token}, popup.Whole, nil); err != nil || len(got) != 1 || !got[0].Private {
		t.Errorf("a text and a secret: %+v %v", got, err)
	}
	// Files that follow each other are one paste; a picture is its own.
	_, got, err = clips(s, []int64{files, more, chart, first, lines, photo, more}, popup.Whole, nil)
	want := []string{"files C:\\a.txt C:\\b.txt C:\\c.txt", "picture a chart", "first" + platform.LineEnd + "  three\r\n  lines \r\nof it\r\n", "picture a photo", "files C:\\c.txt"}
	if err != nil || !reflect.DeepEqual(texts(got), want) {
		t.Errorf("files, pictures and texts: %q %v", texts(got), err)
	}
	// The text of them: a picture's is what is written in it, and one in
	// which nothing is written is passed over among several.
	if _, got, err := clips(s, []int64{first, chart, photo, table}, popup.PlainText, nil); err != nil || !reflect.DeepEqual(texts(got), []string{"first" + platform.LineEnd + "Umsatz" + platform.LineEnd + "2026" + platform.LineEnd + "a\tb"}) {
		t.Errorf("the text of four: %q %v", texts(got), err)
	}
	if _, _, err := clips(s, []int64{photo}, popup.PlainText, nil); !errors.Is(err, errNoText) {
		t.Errorf("the text of a picture without any: %v", err)
	}
	// A picture nobody has read yet is read first: until then nothing is
	// pasted, and it says which one.
	var wait unreadError
	if _, got, err := clips(s, []int64{first, unread, table}, popup.PlainText, nil); !errors.As(err, &wait) || wait.id != unread || got != nil {
		t.Errorf("the text of a picture not read yet: %+v %v", got, err)
	}
	// As a picture it is pasted as a secret would be.
	if _, got, err := clips(s, []int64{unread}, popup.Whole, nil); err != nil || len(got) != 1 || !got[0].Private {
		t.Errorf("a picture not read yet: %+v %v", got, err)
	}
	// What was deleted meanwhile is passed over; if nothing is left,
	// nothing is pasted.
	s.Delete(first)
	if _, got, err := clips(s, []int64{first, table}, popup.Whole, nil); err != nil || !reflect.DeepEqual(texts(got), []string{"a\tb"}) || got[0].HTML == nil {
		t.Errorf("one of two was deleted: %+v %v", got, err)
	}
	if _, _, err := clips(s, []int64{first}, popup.Whole, nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the one entry was deleted: %v", err)
	}
	// What is in the trash can still be pasted from there.
	s.Trash(table)
	if _, got, err := clips(s, []int64{table}, popup.Whole, nil); err != nil || len(got) != 1 {
		t.Errorf("an entry in the trash: %+v %v", got, err)
	}
}
