package ui

import (
	"image"
	"reflect"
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

	pasted     []int64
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
