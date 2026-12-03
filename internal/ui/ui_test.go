package ui

import (
	"fmt"
	"image"
	"image/color"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// desk is a popup without a window: frames are laid out into nothing, keys
// arrive the way a keyboard sends them.
type desk struct {
	t      *testing.T
	u      *UI
	m      *popup.Model
	s      *store.Store
	router input.Router
	ops    op.Ops
	now    time.Time
	size   image.Point

	// The preview's window, with a mouse of its own.
	beside struct {
		router input.Router
		ops    op.Ops
		size   image.Point
	}

	pasted     []int64
	written    []int64 // what Shift+Enter asked for
	hidden     int
	remembered int
}

func newDesk(t *testing.T) *desk {
	t.Helper()
	s, err := store.Open(t.TempDir(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	d := &desk{t: t, s: s, now: time.Date(2026, 12, 2, 18, 21, 30, 0, time.Local), size: image.Pt(900, 560)}
	d.m = &popup.Model{Store: s, Now: func() time.Time { return d.now }}
	theme := &Theme{Shaper: NewShaper()}
	theme.SetDark(true)
	d.u = New(d.m, theme)
	d.u.Paste = func(e store.Entry) { d.pasted = append(d.pasted, e.ID) }
	d.u.PasteText = func(e store.Entry) { d.written = append(d.written, e.ID) }
	d.u.Hide = func() { d.hidden++ }
	d.u.Remember = func() { d.remembered++ }
	return d
}

func (d *desk) add(n store.New) {
	d.t.Helper()
	if n.Kind == "" {
		n.Kind = store.Classify(n.Content, n.Secret)
	}
	if n.Copier == "" {
		n.Copier = "wojtek-work"
	}
	n.At = d.now.Add(-time.Hour)
	if _, err := d.s.Add(n); err != nil {
		d.t.Fatal(err)
	}
}

func (d *desk) open(personas ...string) {
	d.m.Open(personas)
	d.u.Opened()
	d.frame()
	d.frame()
}

func (d *desk) frame() {
	d.ops.Reset()
	d.now = d.now.Add(16 * time.Millisecond)
	gtx := layout.Context{
		Ops: &d.ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(d.size),
		Source: d.router.Source(), Now: d.now,
	}
	d.u.Layout(gtx)
	d.router.Frame(&d.ops)
	// As nclipd does it: while the preview is up, its window is drawn too.
	if d.m.Behind() == popup.Preview {
		if d.beside.size == (image.Point{}) {
			d.beside.size = image.Pt(600, 300)
		}
		d.beside.ops.Reset()
		gtx.Ops, gtx.Constraints, gtx.Source = &d.beside.ops, layout.Exact(d.beside.size), d.beside.router.Source()
		d.u.LayoutPreview(gtx)
		d.beside.router.Frame(&d.beside.ops)
	}
}

// press is a key without text; shift is a letter with Shift held, which a
// keyboard sends as the key and then as the capital letter it types.
func (d *desk) press(name key.Name, mods key.Modifiers) {
	d.router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	d.frame()
}

func (d *desk) shift(letter string) {
	d.router.Queue(key.Event{Name: key.Name(letter), Modifiers: key.ModShift, State: key.Press})
	d.insert(letter)
	d.frame()
	d.frame()
}

func (d *desk) insert(text string) {
	start, end := d.u.search.Selection()
	if d.m.Mode == popup.Tagging {
		start, end = d.u.tag.Selection()
	}
	// As the system sends it: the text, then where the caret is now.
	at := min(start, end) + len([]rune(text))
	d.router.Queue(key.EditEvent{Range: key.Range{Start: min(start, end), End: max(start, end)}, Text: text},
		key.SelectionEvent{Start: at, End: at})
}

func (d *desk) typ(text string) {
	for _, r := range text {
		d.insert(string(r))
		d.frame()
	}
	d.frame()
}

func (d *desk) ids() (ids []int64) {
	for _, e := range d.m.Entries {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestTypingSearchesAndCapitalsAreCommands(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Content: "Rechnung Müller GmbH"})             // 1
	d.add(store.New{Content: "package main\n\nfunc main() {}\n"}) // 2
	d.add(store.New{Content: "pdf of the offer"})                 // 3
	d.open()
	if !reflect.DeepEqual(d.ids(), []int64{3, 2, 1}) {
		t.Fatalf("opened with %v", d.ids())
	}
	d.typ("rechn")
	if d.m.Query != "rechn" || !reflect.DeepEqual(d.ids(), []int64{1}) {
		t.Errorf("typed rechn: query %q, list %v", d.m.Query, d.ids())
	}
	// Shift+P previews; its capital P does not end up in the search.
	d.shift("P")
	if d.m.Mode != popup.Preview || d.m.Query != "rechn" {
		t.Errorf("Shift+P: mode %d, query %q", d.m.Mode, d.m.Query)
	}
	d.press(key.NameEscape, 0)
	if d.m.Mode != popup.List || d.hidden != 0 {
		t.Errorf("Esc from the preview: mode %d, hidden %d", d.m.Mode, d.hidden)
	}
	// Back on the list, typing goes on in the search field.
	d.typ(" m")
	if d.m.Query != "rechn m" || d.u.search.Text() != "rechn m" {
		t.Errorf("typing after the preview: %q / %q", d.m.Query, d.u.search.Text())
	}
	// A lower-case p is just a letter.
	d.u.search.SetText("")
	d.m.SetQuery("")
	d.typ("p")
	if d.m.Mode != popup.List || d.m.Query != "p" || !reflect.DeepEqual(d.ids(), []int64{3, 2}) {
		t.Errorf("typed p: mode %d, query %q, list %v", d.m.Mode, d.m.Query, d.ids())
	}
	// Capitals that are no command, and pasted text, become lower case.
	d.typ("DF")
	if d.m.Query != "pdf" && d.m.Query != "p" {
		t.Errorf("typed DF without Shift held: %q", d.m.Query)
	}
	d.u.search.SetText("")
	d.m.SetQuery("")
	d.insert("PDF Of")
	d.frame()
	d.frame()
	if d.m.Query != "pdf of" || d.m.Mode != popup.List || !reflect.DeepEqual(d.ids(), []int64{3}) {
		t.Errorf("pasted: query %q, mode %d, list %v", d.m.Query, d.m.Mode, d.ids())
	}
	// With Caps Lock on, Shift+P types a small p; it is a command all the same.
	d.router.Queue(key.Event{Name: "D", Modifiers: key.ModShift, State: key.Press})
	d.insert("d")
	d.frame()
	d.frame()
	if d.m.Mode != popup.Details {
		t.Errorf("Shift+D with Caps Lock: mode %d", d.m.Mode)
	}
	d.press(key.NameEscape, 0)
	if d.m.Query != "pdf of" || d.u.search.Text() != "pdf of" {
		t.Errorf("after Shift+D with Caps Lock: %q / %q", d.m.Query, d.u.search.Text())
	}
	// Shift+R on an entry that is no secret says so and types nothing.
	d.shift("R")
	if d.m.Query != "pdf of" || !strings.Contains(d.m.Note, "none") {
		t.Errorf("Shift+R: query %q, note %q", d.m.Query, d.m.Note)
	}
	d.press(key.NameEscape, 0)
	if d.hidden != 1 {
		t.Errorf("Esc on the list hid the popup %d times", d.hidden)
	}
}

func TestKeysOfTheList(t *testing.T) {
	d := newDesk(t)
	for i := 0; i < 60; i++ {
		d.add(store.New{Content: "entry"})
	}
	d.open("wojtek-work", "wojtek-private")
	d.press(key.NameDownArrow, 0)
	d.press(key.NameDownArrow, 0)
	d.press(key.NameUpArrow, 0)
	if d.m.Selected != 1 {
		t.Errorf("down, down, up: %d", d.m.Selected)
	}
	d.press(key.NamePageDown, 0)
	if rows := d.u.rows; rows < 10 || d.m.Selected != 1+rows-1 {
		t.Errorf("page down with %d rows: %d", rows, d.m.Selected)
	}
	// The list follows the selection.
	if first := d.u.list.Position.First; d.m.Selected < first || d.m.Selected >= first+d.u.rows {
		t.Errorf("selected %d is out of view: first %d, %d rows", d.m.Selected, first, d.u.rows)
	}
	d.press(key.NameEnd, key.ModCtrl)
	d.frame()
	if first := d.u.list.Position.First; d.m.Selected != 59 || first < 59-d.u.rows || first > 60-d.u.rows {
		t.Errorf("Ctrl+End: selected %d, first %d", d.m.Selected, d.u.list.Position.First)
	}
	d.press(key.NameHome, key.ModCtrl)
	d.frame()
	if d.m.Selected != 0 || d.u.list.Position.First != 0 {
		t.Errorf("Ctrl+Home: selected %d, first %d", d.m.Selected, d.u.list.Position.First)
	}
	// Tab switches the view and it is remembered; fewer rows fit in two columns.
	plainRows := d.u.rows
	d.press(key.NameTab, 0)
	d.frame()
	if !d.m.Columns || d.remembered != 1 || d.u.rows >= plainRows {
		t.Errorf("Tab: columns %v, remembered %d, rows %d of %d", d.m.Columns, d.remembered, d.u.rows, plainRows)
	}
	// Shift+Tab goes through the personas.
	d.press(key.NameTab, key.ModShift)
	if d.m.Persona != "wojtek-work" || d.remembered != 2 || len(d.m.Entries) != 60 {
		t.Errorf("Shift+Tab: %q, %d entries", d.m.Persona, len(d.m.Entries))
	}
	d.press(key.NameTab, key.ModShift)
	if d.m.Persona != "wojtek-private" || len(d.m.Entries) != 0 {
		t.Errorf("Shift+Tab again: %q, %d entries", d.m.Persona, len(d.m.Entries))
	}
	d.press(key.NameReturn, 0)
	if len(d.pasted) != 0 {
		t.Error("Enter on an empty list pasted something")
	}
	d.press(key.NameTab, key.ModShift)
	d.press(key.NameDownArrow, 0)
	d.press(key.NameReturn, 0)
	if !reflect.DeepEqual(d.pasted, []int64{59}) {
		t.Errorf("Enter pasted %v", d.pasted)
	}
	// In the preview the arrows flip through the entries and Enter still pastes.
	d.shift("P")
	d.press(key.NameDownArrow, 0)
	d.press(key.NameEnter, 0)
	if d.m.Mode != popup.Preview || !reflect.DeepEqual(d.pasted, []int64{59, 58}) {
		t.Errorf("in the preview: mode %d, pasted %v", d.m.Mode, d.pasted)
	}
	d.shift("D")
	if d.m.Mode != popup.Details {
		t.Errorf("Shift+D from the preview: mode %d", d.m.Mode)
	}
	// Tab does not switch the view from here.
	d.press(key.NameTab, 0)
	if !d.m.Columns {
		t.Error("Tab switched the view from the details")
	}
}

func TestTagLine(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Content: "a", Tags: []string{"invoice"}})
	d.add(store.New{Content: "b", Tags: []string{"inbox", "invoice"}})
	d.add(store.New{Content: "the one to tag"})
	d.open()
	d.typ("one")
	d.shift("T")
	if d.m.Mode != popup.Tagging || d.u.tag.Text() != "" || d.m.Query != "one" {
		t.Fatalf("Shift+T: mode %d, tag line %q, query %q", d.m.Mode, d.u.tag.Text(), d.m.Query)
	}
	d.typ("In")
	if d.m.Tag != "in" {
		t.Errorf("typed In: %q", d.m.Tag)
	}
	if rest, offers := d.m.Completion(); rest != "voice" || len(offers) != 2 {
		t.Errorf("offers: %q %v", rest, offers)
	}
	d.press(key.NameTab, 0)
	d.frame()
	if d.u.tag.Text() != "invoice" {
		t.Errorf("Tab completed to %q", d.u.tag.Text())
	}
	d.typ(" #Urgent")
	// Capitals in the tag line are letters, not commands.
	if d.m.Mode != popup.Tagging || d.m.Tag != "invoice #urgent" {
		t.Errorf("typed a second tag: mode %d, %q", d.m.Mode, d.m.Tag)
	}
	d.press(key.NameReturn, 0)
	d.frame()
	e, _ := d.m.Current()
	if d.m.Mode != popup.List || !reflect.DeepEqual(e.Tags, []string{"invoice", "type:text", "urgent"}) || len(d.pasted) != 0 {
		t.Errorf("Enter: mode %d, tags %v, pasted %v", d.m.Mode, e.Tags, d.pasted)
	}
	// The search field has the keyboard again, with what was in it.
	d.typ("x")
	if d.m.Query != "onex" {
		t.Errorf("typing after tagging: %q", d.m.Query)
	}
	d.u.search.SetText("")
	d.m.SetQuery("")
	d.shift("T")
	d.typ("dropped")
	d.press(key.NameEscape, 0)
	if d.m.Mode != popup.List || d.hidden != 0 {
		t.Errorf("Esc on the tag line: mode %d, hidden %d", d.m.Mode, d.hidden)
	}
	// Shift+T opens the line with the entry's tags in it and the caret
	// behind them; what Esc dropped is not there. A tag that is deleted
	// from the line comes off with Enter, and one typed behind goes on.
	d.shift("T")
	if start, end := d.u.tag.Selection(); d.u.tag.Text() != "#invoice #urgent " || d.m.Tag != "#invoice #urgent " || start != 17 || end != 17 {
		t.Fatalf("Shift+T on a tagged entry: field %q, tag %q, caret %d to %d", d.u.tag.Text(), d.m.Tag, start, end)
	}
	d.typ("paid")
	d.router.Queue(key.EditEvent{Range: key.Range{Start: 0, End: 9}, Text: ""}, key.SelectionEvent{Start: 0, End: 0})
	d.frame()
	if d.m.Tag != "#urgent paid" {
		t.Errorf("after deleting the first tag: %q", d.m.Tag)
	}
	d.press(key.NameReturn, 0)
	d.frame()
	if e, _ := d.m.Current(); d.m.Mode != popup.List || !reflect.DeepEqual(e.Tags, []string{"paid", "type:text", "urgent"}) {
		t.Errorf("Enter on the edited line: mode %d, tags %v", d.m.Mode, e.Tags)
	}
}

func TestEveryViewDraws(t *testing.T) {
	d := newDesk(t)
	token := "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"
	d.add(store.New{Content: token})
	d.add(store.New{Content: "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n", App: "code", Title: "main.go"})
	d.add(store.New{Kind: store.Picture, PNG: []byte("not a picture"), Width: 4, Height: 4, Title: "Broken"})
	d.add(store.New{Kind: store.File, Content: "C:\\a.pdf\nC:\\b.pdf"})
	d.add(store.New{Content: strings.Repeat("A long line of ordinary writing. ", 200)})
	d.open()
	for _, dark := range []bool{true, false} {
		d.u.Theme.SetDark(dark)
		for i := 0; i < 5; i++ {
			for _, letter := range []string{"P", "D", "T"} {
				d.shift(letter)
				d.frame()
				d.press(key.NameEscape, 0)
			}
			d.press(key.NameTab, 0)
			d.press(key.NameDownArrow, 0)
		}
		d.press(key.NameHome, key.ModCtrl)
	}
	// A small window and a huge one.
	for _, size := range []image.Point{{200, 120}, {3000, 2000}} {
		d.size = size
		d.frame()
		d.shift("P")
		d.press(key.NameEscape, 0)
	}
	// The secret, masked in the list and whole after Shift+R.
	d.size = image.Pt(900, 560)
	d.press(key.NameEnd, key.ModCtrl)
	e, _ := d.m.Current()
	if d.m.Line(e) != "ghp_…4a" {
		t.Errorf("the secret shows as %q", d.m.Line(e))
	}
	d.shift("R")
	if d.m.Line(e) != token || d.u.search.Text() != "" {
		t.Errorf("after Shift+R: %q, search %q", d.m.Line(e), d.u.search.Text())
	}
}

func TestMarkRects(t *testing.T) {
	theme := &Theme{Shaper: NewShaper()}
	theme.SetDark(false)
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Constraints{Max: image.Pt(600, 200)}}
	width := func(s string) int { return theme.label(gtx, s, sizeText, theme.Pal.Text, face, 1).Size.X }

	// One rectangle where the marked word is drawn.
	rects := theme.markRects(gtx, "one two three", sizeText, face, 1, []popup.Mark{{From: 4, To: 7}})
	if len(rects) != 1 {
		t.Fatalf("rectangles %v", rects)
	}
	near := func(a, b int) bool { return a-b <= 1 && b-a <= 1 }
	if r := rects[0]; !near(r.Min.X, width("one ")) || !near(r.Max.X, width("one two")) || r.Min.Y < 0 || r.Dy() < 10 {
		t.Errorf("rectangle %v, the word is from %d to %d", r, width("one "), width("one two"))
	}

	// Two words, two rectangles; the second is on the second line when the
	// text is broken there.
	narrow := gtx
	narrow.Constraints.Max.X = width("one two") + 4
	rects = theme.markRects(narrow, "one two three", sizeText, face, 2, []popup.Mark{{From: 0, To: 3}, {From: 8, To: 13}})
	if len(rects) != 2 || rects[0].Min.X != 0 || rects[1].Min.Y < rects[0].Max.Y-2 || !near(rects[1].Dx(), width("three")) {
		t.Errorf("rectangles %v", rects)
	}

	// What is cut off has no rectangle.
	rects = theme.markRects(narrow, "one two three four five", sizeText, face, 1, []popup.Mark{{From: 0, To: 3}, {From: 19, To: 23}})
	if len(rects) != 1 || rects[0].Min.X != 0 {
		t.Errorf("rectangles %v", rects)
	}

	// Drawing with marks takes the room that drawing without them takes.
	plain := theme.label(gtx, "one two three", sizeText, theme.Pal.Text, face, 1)
	if got := theme.marked(gtx, "one two three", sizeText, theme.Pal.Text, face, 1, []popup.Mark{{From: 4, To: 7}}); got != plain {
		t.Errorf("marked takes %v, label %v", got, plain)
	}
}

// batch queues text and then a key so that both arrive in one frame, as
// fast typing does.
func (d *desk) batch(text string, name key.Name) {
	at, _ := d.u.search.Selection()
	if d.m.Mode == popup.Tagging {
		at, _ = d.u.tag.Selection()
	}
	for _, r := range text {
		d.router.Queue(key.EditEvent{Range: key.Range{Start: at, End: at}, Text: string(r)}, key.SelectionEvent{Start: at + 1, End: at + 1})
		at++
	}
	d.router.Queue(key.Event{Name: name, State: key.Press})
	d.frame()
	d.frame()
}

// Enter acts on what the field holds once everything typed is in it, also
// when the last letters and Enter come in the same frame.
func TestEnterComesAfterWhatWasTyped(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Content: "the invoice"}) // 1
	d.add(store.New{Content: "a letter"})    // 2
	d.add(store.New{Content: "some notes"})  // 3
	d.open()
	d.batch("invoice", key.NameReturn)
	if !reflect.DeepEqual(d.pasted, []int64{1}) || d.m.Query != "invoice" {
		t.Fatalf("typed invoice and Enter in one frame: pasted %v, query %q", d.pasted, d.m.Query)
	}
	// The same in the tag line: the tag is whole when Enter applies it.
	d.u.search.SetText("")
	d.m.SetQuery("")
	d.shift("T")
	d.batch("urgent", key.NameReturn)
	if e, _ := d.m.Current(); d.m.Mode != popup.List || !reflect.DeepEqual(e.Tags, []string{"type:text", "urgent"}) {
		t.Errorf("typed a tag and Enter in one frame: mode %d, tags %v", d.m.Mode, e.Tags)
	}
}

// A search that can't be read leaves the list of the last one that could.
// Nothing of it is pasted for the search that stands in the field.
func TestNoPasteFromAStaleList(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Content: "the invoice"})
	d.add(store.New{Content: "a letter"})
	d.open()
	d.typ("@!2026-13")
	if !d.m.Stale() || d.m.Note == "" || len(d.m.Entries) != 2 {
		t.Fatalf("a date that is none: stale %v, note %q, %d entries", d.m.Stale(), d.m.Note, len(d.m.Entries))
	}
	d.press(key.NameReturn, 0)
	if len(d.pasted) != 0 || d.hidden != 0 {
		t.Errorf("Enter on a stale list pasted %v", d.pasted)
	}
	// Made a date, the search reads again, and Enter pastes what it found.
	d.u.search.SetText("@!2026-1")
	d.u.search.SetCaret(8, 8)
	d.typ("2")
	if d.m.Stale() || len(d.m.Entries) != 2 {
		t.Fatalf("@!2026-12: stale %v, %d entries", d.m.Stale(), len(d.m.Entries))
	}
	d.press(key.NameReturn, 0)
	if !reflect.DeepEqual(d.pasted, []int64{2}) {
		t.Errorf("Enter on a list that is read: pasted %v", d.pasted)
	}
}

// The letter of a command is taken out of the search field, and nothing
// else is: not what is typed next, and not what was selected.
func TestOnlyTheCommandsLetterIsTakenOut(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Content: "apple pie"})
	d.add(store.New{Content: "a plum"})
	d.open()

	// Shift+P and Shift+P again: back on the list, the next letter stays.
	d.shift("P")
	d.shift("P")
	if d.m.Mode != popup.List {
		t.Fatalf("Shift+P twice: mode %d", d.m.Mode)
	}
	d.typ("a")
	if d.u.search.Text() != "a" || d.m.Query != "a" {
		t.Errorf("typing after Shift+P twice: field %q, query %q", d.u.search.Text(), d.m.Query)
	}
	d.u.search.SetText("")
	d.m.SetQuery("")

	// Shift+D and Shift+D again, then Backspace: it takes one letter.
	d.typ("pl")
	d.shift("D")
	d.shift("D")
	d.typ("u")
	if d.u.search.Text() != "plu" {
		t.Errorf("typing after Shift+D twice: %q", d.u.search.Text())
	}
	d.u.search.SetText("")
	d.m.SetQuery("")

	// Shift+T from the preview: the first letter of the tag stays.
	d.shift("P")
	d.shift("T")
	d.typ("xy")
	if d.m.Mode != popup.Tagging || d.u.tag.Text() != "xy" || d.m.Tag != "xy" {
		t.Errorf("Shift+T from the preview, then xy: mode %d, field %q, tag %q", d.m.Mode, d.u.tag.Text(), d.m.Tag)
	}
	d.press(key.NameEscape, 0)
	d.press(key.NameEscape, 0)

	// Shift+R with the search selected: the R replaces it for a moment, and
	// then the search is as it was, selected.
	d.typ("apple")
	d.u.search.SetCaret(5, 0)
	d.shift("R")
	if start, end := d.u.search.Selection(); d.u.search.Text() != "apple" || d.m.Query != "apple" || start != 5 || end != 0 {
		t.Errorf("Shift+R over a selection: field %q, query %q, selection %d to %d", d.u.search.Text(), d.m.Query, start, end)
	}
	if len(d.m.Entries) != 1 || !strings.Contains(d.m.Note, "none") {
		t.Errorf("Shift+R over a selection: %d entries, note %q", len(d.m.Entries), d.m.Note)
	}

	// The command keeps its entry: its letter never reaches the search, so
	// the list and the selection stay.
	d.u.search.SetText("")
	d.m.SetQuery("")
	d.frame()
	d.press(key.NameDownArrow, 0)
	d.shift("P")
	if e, _ := d.m.Current(); d.m.Mode != popup.Preview || e.ID != 1 || d.m.Query != "" {
		t.Errorf("Shift+P on the second entry: mode %d, entry %d, query %q", d.m.Mode, e.ID, d.m.Query)
	}
	d.press(key.NameEscape, 0)

	// The letter comes a frame after its key: it is still taken out. Any
	// other letter after a command stays.
	d.router.Queue(key.Event{Name: "R", Modifiers: key.ModShift, State: key.Press})
	d.frame()
	d.insert("R")
	d.frame()
	d.frame()
	if d.u.search.Text() != "" {
		t.Errorf("a letter that came a frame late stayed: %q", d.u.search.Text())
	}
	d.router.Queue(key.Event{Name: "R", Modifiers: key.ModShift, State: key.Press})
	d.frame()
	d.typ("a")
	if d.u.search.Text() != "a" {
		t.Errorf("another letter after a command: %q", d.u.search.Text())
	}
}

func TestDetailsStartAtTheirTop(t *testing.T) {
	d := newDesk(t)
	var paths []string
	for i := 0; i < 80; i++ {
		paths = append(paths, fmt.Sprintf(`C:\Users\wjk\Documents\file-%02d.pdf`, i))
	}
	d.add(store.New{Content: strings.Repeat("A long line of ordinary writing.\n", 300)}) // 1
	d.add(store.New{Kind: store.File, Content: strings.Join(paths, "\n")})               // 2
	d.open()
	// The preview of the long text, scrolled; its details start at the top.
	d.press(key.NameDownArrow, 0)
	d.shift("P")
	d.press(key.NamePageDown, 0)
	d.frame()
	if d.u.body.Position.First == 0 {
		t.Fatal("PageDown did not scroll the preview")
	}
	d.shift("D")
	d.frame()
	if d.u.facts.Position.First != 0 || d.u.facts.Position.Offset != 0 {
		t.Errorf("the details opened at row %d", d.u.facts.Position.First)
	}
	// PageDown scrolls long details and stays with the entry; another
	// entry's start at the top again.
	d.press(key.NameUpArrow, 0)
	d.press(key.NamePageDown, 0)
	d.frame()
	if e, _ := d.m.Current(); e.ID != 2 || d.u.facts.Position.First == 0 {
		t.Errorf("PageDown in the details: entry %d, first row %d", e.ID, d.u.facts.Position.First)
	}
	d.press(key.NameDownArrow, 0)
	d.frame()
	if d.u.facts.Position.First != 0 {
		t.Errorf("the next entry's details opened at row %d", d.u.facts.Position.First)
	}
}

func TestSecretPictureIsShownWhenRevealed(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Kind: store.Picture, PNG: []byte("not a picture"), Width: 40, Height: 30, Title: "Bank", Tags: []string{"secret"}})
	d.open()
	d.shift("P")
	d.frame()
	e, _ := d.m.Current()
	if _, read := d.u.pics.held[e.ID]; d.m.Mode != popup.Preview || read {
		t.Fatalf("the preview of a secret picture: mode %d, file read %v", d.m.Mode, read)
	}
	d.shift("R")
	d.frame()
	if _, read := d.u.pics.held[e.ID]; !read || d.m.Note != "" {
		t.Errorf("after Shift+R: file read %v, note %q", read, d.m.Note)
	}
}

// The preview asks for a window as large as what it shows.
func TestPreviewWantsTheSizeOfItsContent(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Kind: store.Picture, PNG: []byte("not a picture"), Width: 700, Height: 300, Title: "Shot"})                      // 1
	d.add(store.New{Kind: store.Picture, PNG: []byte("not a picture"), Width: 4000, Height: 1000, Title: "Wide"})                    // 2
	d.add(store.New{Content: strings.Repeat("A long line of ordinary writing that goes on. ", 400)})                                 // 3
	d.add(store.New{Content: "package main\n\nfunc main() {\n\tprintln(\"a fairly long line of code, longer than the rest\")\n}\n"}) // 4
	d.add(store.New{Content: "a short line"})                                                                                        // 5
	d.open()
	d.frame()
	if d.u.PreviewWant != (image.Point{}) {
		t.Errorf("the list wants a preview of %v", d.u.PreviewWant)
	}
	max := image.Pt(1600, 900)
	d.u.PreviewMax = max
	d.shift("P")
	short := d.u.PreviewWant
	if short.X != 600 || short.Y < 70 || short.Y > 100 {
		t.Errorf("a short line wants %v", short)
	}
	// The window given, the line is drawn in it and wants the same.
	d.beside.size = short
	d.frame()
	d.frame()
	if d.u.PreviewWant != short {
		t.Errorf("in its window the short line wants %v, not %v", d.u.PreviewWant, short)
	}
	d.press(key.NameDownArrow, 0)
	d.frame()
	code := d.u.PreviewWant
	if code.X < 600 || code.X >= 800 || code.Y <= short.Y || code.Y > 220 {
		t.Errorf("five lines of code want %v", code)
	}
	// Given that window, no line of the code wraps.
	d.beside.size = code
	d.frame()
	d.frame()
	if len(d.u.text.lines) != 5 || d.u.PreviewWant != code {
		t.Errorf("the code in its window: %d lines, wants %v", len(d.u.text.lines), d.u.PreviewWant)
	}
	d.press(key.NameDownArrow, 0)
	d.frame()
	// One very long line of writing wraps at a width that reads well; it
	// does not ask for the whole width of the screen.
	if got := d.u.PreviewWant; got.X < 880 || got.X > 880+60 || got.Y != max.Y {
		t.Errorf("a long text wants %v", got)
	}
	d.press(key.NameDownArrow, 0)
	d.frame()
	if got := d.u.PreviewWant; got.X != 1600 || got.Y < 400+40 || got.Y > 400+70 {
		t.Errorf("a picture of 4000×1000 wants %v", got)
	}
	d.press(key.NameDownArrow, 0)
	d.frame()
	if got := d.u.PreviewWant; got.X != 700+16 || got.Y < 300+16+40 || got.Y > 300+16+60 {
		t.Errorf("a picture of 700×300 wants %v", got)
	}
	d.press(key.NameEscape, 0)
	d.frame()
	if d.u.PreviewWant != (image.Point{}) {
		t.Errorf("back on the list it wants %v", d.u.PreviewWant)
	}
}

// A secret picture next to the one in the preview is not read ahead: its
// file is opened only once Shift+R has shown it.
func TestSecretNeighbourIsNotReadAhead(t *testing.T) {
	d := newDesk(t)
	// Each its own picture: a copy of a tagged one would take its tags.
	d.add(store.New{Kind: store.Picture, PNG: []byte("not a picture, 1"), Width: 40, Height: 30, Title: "Older"})                          // 1
	d.add(store.New{Kind: store.Picture, PNG: []byte("not a picture, 2"), Width: 40, Height: 30, Title: "Bank", Tags: []string{"secret"}}) // 2
	d.add(store.New{Kind: store.Picture, PNG: []byte("not a picture, 3"), Width: 40, Height: 30, Title: "Newer"})                          // 3
	d.open()
	held := func() (ids []int64) {
		d.u.pics.mu.Lock()
		defer d.u.pics.mu.Unlock()
		for id := range d.u.pics.held {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		return ids
	}
	d.shift("P")
	d.frame()
	if got := held(); !slices.Equal(got, []int64{3}) {
		t.Errorf("with the newer picture in the preview, read: %v", got)
	}
	d.press(key.NameDownArrow, 0)
	d.frame()
	if got := held(); slices.Contains(got, 2) {
		t.Errorf("with the secret picture in the preview, not revealed, read: %v", got)
	}
	d.press(key.NameDownArrow, 0)
	d.frame()
	if got := held(); !slices.Equal(got, []int64{1}) {
		t.Errorf("with the older picture in the preview, read: %v", got)
	}
	// Revealed, it is read like any other: itself, and as a neighbour.
	d.press(key.NameUpArrow, 0)
	d.shift("R")
	d.frame()
	d.press(key.NameUpArrow, 0)
	d.frame()
	if got := held(); !slices.Equal(got, []int64{2, 3}) {
		t.Errorf("after Shift+R, with the newer picture in the preview, read: %v", got)
	}
}

// A command's letter that never came as typed text is forgotten when the
// list is left: back on the list, the same letter typed is a letter.
func TestALetterExpectedIsForgottenOffTheList(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Content: "pdf of the offer"})
	d.open()
	d.press("P", key.ModShift) // the key alone; its letter does not follow
	if d.m.Mode != popup.Preview {
		t.Fatalf("mode %d", d.m.Mode)
	}
	d.press(key.NameEscape, 0)
	if d.m.Mode != popup.List {
		t.Fatalf("mode %d", d.m.Mode)
	}
	d.typ("p")
	if got := d.u.search.Text(); got != "p" {
		t.Errorf("the search field has %q, want the p that was typed", got)
	}
}

// In the two-column view the type word has the colour of its type, on the
// dark popup and on the light one; "text" keeps the colour it had.
func TestTypeWordColours(t *testing.T) {
	hex := func(c color.NRGBA) string { return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B) }
	for kind, want := range map[string][2]string{
		store.Picture: {"#C58BD9", "#8E44AD"},
		store.Link:    {"#71D5D5", "#177E7E"},
		store.File:    {"#88BFE0", "#2F6EA5"},
		store.Secret:  {"#CD7C70", "#B04A3C"},
		store.Text:    {hex(Dark.Muted), hex(Light.Muted)},
	} {
		e := store.Entry{Kind: kind, Lines: 12}
		if dark, light := hex(Dark.kind(e)), hex(Light.kind(e)); dark != want[0] || light != want[1] {
			t.Errorf("%s: %s on dark and %s on light, want %s and %s", kind, dark, light, want[0], want[1])
		}
	}
}

func TestShiftEnterAsksForAPicturesText(t *testing.T) {
	d := newDesk(t)
	d.add(store.New{Content: "a note"})                                                               // 1
	d.add(store.New{Kind: store.Picture, PNG: []byte("png"), Width: 640, Height: 480, Title: "Shot"}) // 2
	if _, err := d.s.SetText(2, "Rechnung für Jörg\nBetrag: 148,00 €"); err != nil {
		t.Fatal(err)
	}
	d.open()
	// Enter pastes the entry, Shift+Enter asks for what is written in it;
	// neither puts anything into the search field.
	d.press(key.NameReturn, 0)
	d.press(key.NameReturn, key.ModShift)
	d.press(key.NameEnter, key.ModShift)
	if !reflect.DeepEqual(d.pasted, []int64{2}) || !reflect.DeepEqual(d.written, []int64{2, 2}) || d.u.search.Text() != "" {
		t.Fatalf("pasted %v, text asked of %v, search %q", d.pasted, d.written, d.u.search.Text())
	}
	// It is the selected entry's, whatever that is, in the details too.
	d.press(key.NameDownArrow, 0)
	d.shift("D")
	d.press(key.NameReturn, key.ModShift)
	if !reflect.DeepEqual(d.written, []int64{2, 2, 1}) {
		t.Errorf("text asked of %v", d.written)
	}
	d.press(key.NameEscape, 0)
	// Both views draw a picture with its text, found by a word of it.
	d.typ("betrag")
	if got := d.ids(); !reflect.DeepEqual(got, []int64{2}) {
		t.Fatalf("found %v for %q", got, d.u.search.Text())
	}
	d.press(key.NameTab, 0)
	d.frame()
	d.shift("D")
	d.frame()
	d.press(key.NameEscape, 0)
	// A search that can't be read yet has found nothing to paste.
	d.typ(" @!2026-12-")
	d.press(key.NameReturn, key.ModShift)
	if len(d.written) != 3 || !d.m.Stale() {
		t.Errorf("Shift+Enter on a stale list: %v, stale %v", d.written, d.m.Stale())
	}
}
