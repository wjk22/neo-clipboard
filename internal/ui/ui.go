package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"time"
	"unicode"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"

	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// UI is the popup on screen.
type UI struct {
	M     *popup.Model
	Theme *Theme

	// What the program around the popup does for it.
	Paste      func(store.Entry) // Enter: paste this entry where the popup was called from
	PasteText  func(store.Entry) // Shift+Enter: paste the text alone: of a picture what is written in it, of a rich copy its plain text
	Hide       func()            // Esc on the list
	Remember   func()            // the view or the persona changed
	Invalidate func()            // draw again: a picture has been read
	Paused     func() bool       // recording is paused

	// The preview has a window of its own, which LayoutPreview draws.
	// PreviewMax is the largest that window may be, in pixels; the program
	// around the popup says so. PreviewWant is how large the preview wants
	// it for what it shows, no larger than that; nothing while there is no
	// preview, or no PreviewMax.
	PreviewMax, PreviewWant image.Point

	search, tag       widget.Editor
	list, body, facts layout.List
	clicks            []widget.Clickable

	refocus  bool     // give the keyboard back to the field
	expect   expected // a command whose letter has not arrived as typed text yet
	shownID  int64    // the selection at the last frame, to keep it in view when it moves
	shownAt  int
	rows     int         // how many rows of the list fit
	bodyRows int         // how many lines of the preview fit
	window   image.Point // the size of the preview's window
	viewed   struct {    // what the preview or the details showed at the last frame
		mode popup.Mode
		id   int64
	}

	text    shownText
	pics    pictures
	focused event.Tag
}

// New makes the popup's window content for a model.
func New(m *popup.Model, t *Theme) *UI {
	u := &UI{M: m, Theme: t}
	u.search.SingleLine, u.tag.SingleLine = true, true
	u.list.Axis, u.body.Axis, u.facts.Axis = layout.Vertical, layout.Vertical, layout.Vertical
	u.Paste, u.Hide, u.Remember, u.Invalidate = func(store.Entry) {}, func() {}, func() {}, func() {}
	u.PasteText = func(e store.Entry) { u.Paste(e) }
	u.Paused = func() bool { return false }
	return u
}

// Opened is called when the popup comes up: an empty search field that has
// the keyboard, the list at its top.
func (u *UI) Opened() {
	u.search.SetText("")
	u.tag.SetText("")
	u.list.Position, u.body.Position, u.facts.Position = layout.Position{}, layout.Position{}, layout.Position{}
	u.refocus, u.expect, u.shownID = true, expected{}, 0
}

// The keys the popup takes before the search field sees them. Letters with
// Shift are commands; everything else that is typed is the search.
var keys = func() []event.Filter {
	f := []event.Filter{
		key.Filter{Name: key.NameUpArrow}, key.Filter{Name: key.NameDownArrow},
		key.Filter{Name: key.NamePageUp}, key.Filter{Name: key.NamePageDown},
		key.Filter{Name: key.NameHome, Required: key.ModCtrl}, key.Filter{Name: key.NameEnd, Required: key.ModCtrl},
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameReturn, Optional: key.ModShift}, key.Filter{Name: key.NameEnter, Optional: key.ModShift},
		key.Filter{Name: key.NameTab, Optional: key.ModShift},
	}
	for _, letter := range "PDTR" {
		f = append(f, key.Filter{Name: key.Name(string(letter)), Required: key.ModShift})
	}
	return f
}()

// pressed are the keys of this frame, in their order.
func (u *UI) pressed(gtx C) (pressed []key.Event) {
	for {
		ev, ok := gtx.Event(keys...)
		if !ok {
			return pressed
		}
		if k, ok := ev.(key.Event); ok && k.State == key.Press {
			pressed = append(pressed, k)
		}
	}
}

// command is the letter of a key that is a command, or 0.
func command(k key.Event) rune {
	if len(k.Name) == 1 && strings.Contains("PDTR", string(k.Name)) {
		return rune(k.Name[0])
	}
	return 0
}

// expected is the letter of a command that was given while the search field
// had the keyboard, and that the keyboard has not typed yet.
type expected struct {
	letter rune
	at     time.Time
}

// field is an input line as it was before something was typed into it.
type field struct {
	e             *widget.Editor
	text          string
	caret, anchor int
}

// edits takes what was typed in this frame into the field that has the
// keyboard, before the frame's keys are acted on: Enter pastes what the
// search found once all of it was typed, and tags what the tag line holds.
//
// The key of a command types its letter as well, whatever the keyboard makes
// of it (with Caps Lock on, Shift+P types a small p). That letter is taken
// out again before the search sees it. Every other capital becomes a small
// letter: the search knows no upper case, and capitals are commands. In the
// tag line there are no commands, and capitals just become small.
func (u *UI) edits(gtx C, pressed []key.Event) {
	var e *widget.Editor
	switch u.M.Mode {
	case popup.List:
		e = &u.search
	case popup.Tagging:
		e, u.expect = &u.tag, expected{}
	default:
		// The preview and the details have no field; what is typed there
		// goes nowhere. A letter the list still waited for is forgotten.
		u.expect = expected{}
		return
	}
	was := field{e: e, text: e.Text()}
	was.caret, was.anchor = e.Selection()
	changed := false
	for {
		ev, ok := e.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			changed = true
		}
	}
	if changed {
		if text := e.Text(); strings.ToLower(text) != text {
			caret, anchor := e.Selection()
			e.SetText(strings.ToLower(text))
			e.SetCaret(min(caret, e.Len()), min(anchor, e.Len()))
		}
	}
	if e == &u.tag {
		if changed {
			u.M.SetTag(e.Text())
		}
		return
	}
	// A command of an earlier frame whose letter comes only now: it is taken
	// out if it is all that was typed, and otherwise the typing is left alone.
	if x := u.expect; changed && x.letter != 0 {
		if gtx.Now.Sub(x.at) < 500*time.Millisecond {
			was.untype(x.letter, true)
		}
		u.expect = expected{}
	}
	for _, k := range pressed {
		if letter := command(k); letter != 0 && !(changed && was.untype(letter, false)) {
			u.expect = expected{letter, gtx.Now}
		}
	}
	if changed {
		u.M.SetQuery(e.Text())
	}
}

// untype takes a command's letter out of what was typed into the field since
// f was noted, and reports whether it was there. When the letter is all
// that was typed, the field is again as it was, with what was selected. When
// alone is not asked for and more was typed in the same moment, the last
// such letter of it goes.
func (f field) untype(letter rune, alone bool) bool {
	letter = unicode.ToLower(letter)
	from, to := min(f.caret, f.anchor), max(f.caret, f.anchor)
	was, is := []rune(f.text), []rune(f.e.Text())
	n := len(is) - (len(was) - (to - from)) // so many letters were typed over the selection
	if n < 1 || from+n > len(is) || string(is[:from]) != string(was[:from]) || string(is[from+n:]) != string(was[to:]) {
		return false
	}
	if n == 1 {
		if is[from] != letter {
			return false
		}
		f.e.SetText(f.text)
		f.e.SetCaret(f.caret, f.anchor)
		return true
	}
	if alone {
		return false
	}
	for i := from + n - 1; i >= from; i-- {
		if is[i] == letter {
			f.e.SetText(string(append(is[:i:i], is[i+1:]...)))
			f.e.SetCaret(from+n-1, from+n-1)
			return true
		}
	}
	return false
}

func (u *UI) key(gtx C, k key.Event) {
	m := u.M
	if m.Mode == popup.Tagging {
		switch k.Name {
		case key.NameReturn, key.NameEnter:
			m.ApplyTag()
		case key.NameTab:
			m.Complete()
			u.tag.SetText(m.Tag)
			u.tag.SetCaret(u.tag.Len(), u.tag.Len())
		case key.NameEscape:
			m.Escape()
		}
		return
	}
	switch k.Name {
	case key.NameUpArrow:
		m.Move(-1)
	case key.NameDownArrow:
		m.Move(1)
	case key.NamePageUp, key.NamePageDown:
		by := 1
		if k.Name == key.NamePageUp {
			by = -1
		}
		switch m.Mode {
		case popup.Preview:
			u.body.ScrollBy(float32(by * max(1, u.bodyRows-1)))
		case popup.Details:
			u.facts.ScrollBy(float32(by * max(1, u.facts.Position.Count-1)))
		default:
			m.Move(by * max(1, u.rows-1))
		}
	case key.NameHome:
		m.Move(-len(m.Entries))
	case key.NameEnd:
		m.Move(len(m.Entries))
	case key.NameEscape:
		if m.Escape() {
			u.Hide()
		}
	case key.NameReturn, key.NameEnter:
		u.paste(k.Modifiers.Contain(key.ModShift))
	case key.NameTab:
		if k.Modifiers.Contain(key.ModShift) {
			m.CyclePersona()
			u.Remember()
		} else if m.Mode == popup.List {
			m.ToggleView()
			u.Remember()
		}
	default: // P, D, T or R with Shift
		m.Command(command(k))
		if m.Mode == popup.Tagging {
			// The line has the entry's tags; typing goes on behind them.
			u.tag.SetText(m.Tag)
			u.tag.SetCaret(u.tag.Len(), u.tag.Len())
		}
	}
}

// paste pastes the selected entry, or with Shift its text alone: what is
// written in a picture, the plain text of a rich copy; unless the list is not what the search field asks for:
// then there is nothing this search has found.
func (u *UI) paste(written bool) {
	e, ok := u.M.Current()
	switch {
	case !ok || u.M.Stale():
	case written:
		u.PasteText(e)
	default:
		u.Paste(e)
	}
}

// Release lets go of what the popup held to show its last use: the
// pictures and the text of the preview. They are read again when needed.
func (u *UI) Release() {
	u.pics.keep()
	u.text = shownText{}
}

// Blank draws the popup's ground and nothing on it, for the moments the
// window exists but is not in use.
func (u *UI) Blank(gtx C) D {
	fill(gtx, u.Theme.Pal.Back, image.Rectangle{Max: gtx.Constraints.Max})
	return D{Size: gtx.Constraints.Max}
}

// Layout draws the popup and takes its keys.
func (u *UI) Layout(gtx C) D {
	pressed := u.pressed(gtx)
	u.edits(gtx, pressed)
	for _, k := range pressed {
		u.key(gtx, k)
	}
	// Another entry, or another view of it, starts at its top.
	if e, _ := u.M.Current(); u.viewed.mode != u.M.Behind() || u.viewed.id != e.ID {
		u.viewed.mode, u.viewed.id = u.M.Behind(), e.ID
		u.body.Position, u.facts.Position = layout.Position{}, layout.Position{}
	}
	if u.M.Behind() != popup.Preview {
		u.PreviewWant = image.Point{}
	}
	fill(gtx, u.Theme.Pal.Back, image.Rectangle{Max: gtx.Constraints.Max})
	d := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.top),
		layout.Rigid(u.Theme.rule),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			if u.M.Behind() == popup.Details {
				return u.details(gtx)
			}
			// The preview is in its own window; the list stays here.
			return u.entries(gtx)
		}),
		layout.Rigid(u.Theme.rule),
		layout.Rigid(u.foot),
	)
	// The keyboard belongs to the field that is shown; a click elsewhere
	// doesn't take it away. The preview and the details have no field, and
	// what is typed there goes nowhere.
	var want event.Tag
	switch u.M.Mode {
	case popup.List:
		want = &u.search
	case popup.Tagging:
		want = &u.tag
	}
	if u.refocus || want != u.focused || (want != nil && !gtx.Focused(want)) {
		gtx.Execute(key.FocusCmd{Tag: want})
		u.refocus, u.focused = false, want
	}
	return d
}

// top is the first row: the search field, or the tag line, or what entry
// the details show; and in its corner the persona. While the preview is up,
// the search is shown as it was typed, and takes no typing.
func (u *UI) top(gtx C) D {
	t, m := u.Theme, u.M
	return band(gtx, gtx.Dp(rowTop), func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				switch {
				case m.Mode == popup.Tagging:
					return u.tagLine(gtx)
				case m.Mode == popup.List:
					return u.field(gtx, &u.search, "search: words  #tag  @copier  @!today  0x3f", "")
				case m.Mode == popup.Preview:
					return t.label(gtx, u.search.Text(), sizeSearch, t.Pal.Muted, face, 1)
				}
				return u.heading(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: edge}.Layout),
			layout.Rigid(u.corner),
		)
	})
}

// heading says what entry is shown: its number, type, time and tags.
func (u *UI) heading(gtx C) D {
	t, m := u.Theme, u.M
	e, ok := m.Current()
	if !ok {
		return D{}
	}
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return t.label(gtx, store.Number(e.ID)+"  ", sizeSearch, t.Pal.Muted, mono, 1)
		}),
		layout.Rigid(func(gtx C) D {
			return t.label(gtx, e.KindLabel()+"   "+popup.When(e)+"   ", sizeSearch, t.Pal.Text, face, 1)
		}),
		layout.Flexed(1, func(gtx C) D {
			tags := popup.TagLine(e)
			return t.marked(gtx, tags, sizeText, t.Pal.Muted, face, 1, m.TagMarks(tags))
		}),
	)
}

// LayoutPreview draws the preview's window: a row that says what entry it
// is, by which the window is moved with the mouse, and the entry whole. The
// keys are the popup's: its window has the keyboard.
func (u *UI) LayoutPreview(gtx C) D {
	u.window, u.PreviewWant = gtx.Constraints.Max, image.Point{}
	fill(gtx, u.Theme.Pal.Back, image.Rectangle{Max: gtx.Constraints.Max})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			d := band(gtx, gtx.Dp(rowTop), u.heading)
			defer clip.Rect(image.Rectangle{Max: d.Size}).Push(gtx.Ops).Pop()
			system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
			return d
		}),
		layout.Rigid(u.Theme.rule),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return u.preview(gtx)
		}),
	)
}

// band is a row of a given height across the popup, its content between the
// edges and in the middle of its height.
func band(gtx C, height int, content layout.Widget) D {
	size := image.Pt(gtx.Constraints.Max.X, height)
	gtx.Constraints = layout.Exact(size)
	layout.Inset{Left: edge, Right: edge}.Layout(gtx, func(gtx C) D {
		return layout.Center.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return content(gtx)
		})
	})
	return D{Size: size}
}

// corner says whose copies are listed, whose new copies are, and that
// recording is paused.
func (u *UI) corner(gtx C) D {
	t := u.Theme
	who, c := "all", t.Pal.Muted
	if u.M.Persona != "" {
		who, c = u.M.Persona, t.Pal.Accent
	} else if u.M.Active != "" {
		who = "all  ·  copying as " + u.M.Active
	}
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			if !u.Paused() {
				return D{}
			}
			return t.label(gtx, "paused  ·  ", sizeText, t.Pal.Attention, face, 1)
		}),
		layout.Rigid(func(gtx C) D { return t.label(gtx, who, sizeText, c, face, 1) }),
	)
}

// field draws an input line: its text, or while it is empty what belongs
// there, and after the text the rest of a word that is offered.
func (u *UI) field(gtx C, e *widget.Editor, empty, offer string) D {
	t := u.Theme
	return layout.Stack{Alignment: layout.W}.Layout(gtx,
		layout.Expanded(func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			switch {
			case e.Len() == 0:
				return t.label(gtx, empty, sizeSearch, t.Pal.Faint, face, 1)
			case offer != "":
				// The offer starts where the typed text ends.
				m := op.Record(gtx.Ops)
				typed := t.label(gtx, e.Text(), sizeSearch, t.Pal.Text, face, 1)
				m.Stop()
				defer op.Offset(image.Pt(typed.Size.X, 0)).Push(gtx.Ops).Pop()
				return t.label(gtx, offer, sizeSearch, t.Pal.Faint, face, 1)
			}
			return D{}
		}),
		layout.Stacked(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return e.Layout(gtx, t.Shaper, font.Font{Typeface: face}, sizeSearch, ink(gtx, t.Pal.Text), ink(gtx, t.Pal.Selected))
		}),
	)
}

// tagLine is the one line that takes tags for the selected entry.
func (u *UI) tagLine(gtx C) D {
	t, m := u.Theme, u.M
	e, _ := m.Current()
	rest, _ := m.Completion()
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return t.label(gtx, "tag "+store.Number(e.ID)+"   ", sizeSearch, t.Pal.Muted, face, 1)
		}),
		layout.Flexed(1, func(gtx C) D { return u.field(gtx, &u.tag, "#tag …", rest) }),
	)
}

// entries is the list, in the plain view or the two-column view. Only the
// rows in view are drawn.
func (u *UI) entries(gtx C) D {
	t, m := u.Theme, u.M
	if len(m.Entries) == 0 {
		words := "Nothing found."
		if m.Query == "" && m.Persona == "" {
			words = "Nothing copied yet."
		}
		return layout.Center.Layout(gtx, func(gtx C) D { return t.label(gtx, words, sizeText, t.Pal.Muted, face, 1) })
	}
	height := gtx.Dp(rowPlain)
	if m.Columns {
		height = gtx.Dp(rowColumns)
	}
	u.rows = max(1, gtx.Constraints.Max.Y/height)
	if e, _ := m.Current(); e.ID != u.shownID || m.Selected != u.shownAt {
		// The selection moved: bring it into view.
		switch first := u.list.Position.First; {
		case m.Selected < first || (m.Selected == first && u.list.Position.Offset > 0):
			u.list.ScrollTo(m.Selected)
		case m.Selected >= first+u.rows:
			u.list.ScrollTo(m.Selected - u.rows + 1)
		}
		u.shownID, u.shownAt = e.ID, m.Selected
	}
	if len(u.clicks) < len(m.Entries) {
		u.clicks = append(u.clicks, make([]widget.Clickable, len(m.Entries)-len(u.clicks))...)
	}
	return u.list.Layout(gtx, len(m.Entries), func(gtx C, i int) D {
		// The mouse is never needed, but it works: a click selects, a
		// double click pastes.
		for {
			click, ok := u.clicks[i].Update(gtx)
			if !ok {
				break
			}
			m.Selected, u.shownID = i, m.Entries[i].ID
			u.shownAt = i
			if click.NumClicks >= 2 {
				u.paste(false)
			}
			gtx.Execute(op.InvalidateCmd{})
		}
		return u.clicks[i].Layout(gtx, func(gtx C) D { return u.row(gtx, m.Entries[i], i == m.Selected, height) })
	})
}

func (u *UI) row(gtx C, e store.Entry, selected bool, height int) D {
	t, m := u.Theme, u.M
	if selected {
		fill(gtx, t.Pal.Selected, image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, height)})
	}
	line := shorten(m.Line(e))
	return band(gtx, height, func(gtx C) D {
		if !m.Columns {
			// The plain view: the content and nothing else.
			return t.marked(gtx, line, sizeText, t.Pal.Text, face, 1, m.MarksIn(e, line))
		}
		// The two columns: the content on two lines, and beside it, always
		// as wide, the number, the type and the time over the tags. The
		// number is bold, and the type word has the colour of its type. A
		// picture's second line is the start of what is written in it.
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				written := shorten(m.Written(e))
				if written == "" {
					return t.marked(gtx, line, sizeText, t.Pal.Text, face, 2, m.MarksIn(e, line))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return t.marked(gtx, line, sizeText, t.Pal.Text, face, 1, m.MarksIn(e, line)) }),
					layout.Rigid(func(gtx C) D {
						return t.marked(gtx, written, sizeText, t.Pal.Text, face, 1, m.WrittenMarks(e, written))
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Width: edge}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(rightWidth), gtx.Dp(rightWidth)
				cell := func(width unit.Dp, s string, c color.NRGBA, f font.Font) layout.FlexChild {
					return layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(width), gtx.Dp(width)
						return t.written(gtx, s, sizeSmall, c, f, 1)
					})
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
							cell(54, store.Number(e.ID), t.Pal.Text, font.Font{Typeface: mono, Weight: font.Bold}),
							cell(96, e.KindLabel(), t.Pal.kind(e), font.Font{Typeface: face}),
							cell(142, popup.When(e), t.Pal.Muted, font.Font{Typeface: face}))
					}),
					layout.Rigid(layout.Spacer{Height: 3}.Layout),
					layout.Rigid(func(gtx C) D {
						tags := popup.TagLine(e)
						return t.marked(gtx, tags, sizeSmall, t.Pal.Muted, face, 1, m.TagMarks(tags))
					}),
				)
			}),
		)
	})
}

// shorten makes a line fit for drawing: no control characters, and no more
// of it than a row can show.
func shorten(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 400 {
		s = string(r[:400])
	}
	return s
}

// details lists the selected entry's particulars.
func (u *UI) details(gtx C) D {
	t := u.Theme
	e, ok := u.M.Current()
	if !ok {
		return D{Size: gtx.Constraints.Max}
	}
	rows := u.M.Details(e)
	return layout.UniformInset(edge).Layout(gtx, func(gtx C) D {
		return u.facts.Layout(gtx, len(rows), func(gtx C, i int) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(96), gtx.Dp(96)
						return t.label(gtx, rows[i].Name, sizeText, t.Pal.Muted, face, 1)
					}),
					layout.Flexed(1, func(gtx C) D {
						// The search looks into the window's title, the tags
						// and what is written in a picture, so what it found
						// there is marked.
						value := shorten(rows[i].Value)
						var marks []popup.Mark
						switch {
						case rows[i].Name == "Window" || rows[i].Written:
							marks = u.M.Marks(value)
						case rows[i].Name == "Tags":
							marks = u.M.TagMarks(value)
						}
						return t.marked(gtx, value, sizeText, t.Pal.Text, face, 4, marks)
					}),
				)
			})
		})
	})
}

// foot is the last row: what the keys do here, or what is wrong, and where
// in the list the selection is.
func (u *UI) foot(gtx C) D {
	t, m := u.Theme, u.M
	words, c := "", t.Pal.Muted
	switch {
	case m.Note != "":
		words, c = m.Note, t.Pal.Attention
	case m.Mode == popup.Tagging:
		if _, offers := m.Completion(); len(offers) > 0 {
			words = "#" + strings.Join(offers, "  #") + "      "
		}
		words += "Tab complete   Enter save   Esc cancel"
	case m.Mode == popup.List:
		words = "Enter paste   Shift+Enter paste text   Tab view   Shift+Tab persona   Shift+P preview   Shift+D details   Shift+T tag   Shift+R reveal   Esc close"
	default:
		words = "↑ ↓ previous, next   PgUp PgDn scroll   Enter paste   Shift+Enter paste text   Shift+P preview   Shift+D details   Shift+T tag   Shift+R reveal   Esc back"
	}
	where := ""
	if len(m.Entries) > 0 {
		where = fmt.Sprintf("%d of %d", m.Selected+1, len(m.Entries))
		if m.More() {
			where += "+"
		}
	}
	return band(gtx, gtx.Dp(rowFoot), func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return t.label(gtx, words, sizeSmall, c, face, 1) }),
			layout.Rigid(layout.Spacer{Width: edge}.Layout),
			layout.Rigid(func(gtx C) D { return t.label(gtx, where, sizeSmall, t.Pal.Muted, face, 1) }),
		)
	})
}
