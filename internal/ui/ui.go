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
	Paste      func(ids []int64, form popup.Form) // Enter, Shift+Enter, Ctrl+Enter: paste these entries, in this order, where the popup was called from
	Hide       func()                             // Esc on the list
	Remember   func()                             // the view or the persona changed
	Invalidate func()                             // draw again: a picture has been read
	Paused     func() bool                        // recording is paused

	// The panel, with the preview or the details of the selected entry, has
	// a window of its own, which LayoutPanel draws. PanelMax is the largest
	// that window may be, in pixels; the program around the popup says so.
	// PanelWant is how large the panel wants it for what it shows, no
	// larger than that; nothing while there is no panel, or no PanelMax.
	PanelMax, PanelWant image.Point
	// Fixed: the panel is no window of its own but a part of the popup's,
	// as on KDE Plasma, and nothing moves it with the mouse.
	Fixed bool

	search, tag, value           widget.Editor
	list, body, facts, sets, aid layout.List
	clicks                       []widget.Clickable

	refocus  bool     // give the keyboard back to the field
	expect   expected // a command whose letter has not arrived as typed text yet
	moved    bool     // the last key moved in the list or marked: Space marks on
	marking  bool     // Space is a mark in this frame, and no space in the search
	shownID  int64    // the selection at the last frame, to keep it in view when it moves
	shownAt  int
	rows     int         // how many rows of the list fit
	bodyRows int         // how many lines of the preview fit
	window   image.Point // the size of the panel's window
	viewed   struct {    // what the panel showed at the last frame
		mode popup.Mode
		id   int64
	}
	factsFor  factsKey    // what the details were measured for
	factsWant image.Point // and how much room they want

	text    shownText
	pics    pictures
	focused event.Tag
}

// New makes the popup's window content for a model.
func New(m *popup.Model, t *Theme) *UI {
	u := &UI{M: m, Theme: t}
	u.search.SingleLine, u.tag.SingleLine, u.value.SingleLine = true, true, true
	u.list.Axis, u.body.Axis, u.facts.Axis, u.sets.Axis, u.aid.Axis = layout.Vertical, layout.Vertical, layout.Vertical, layout.Vertical, layout.Vertical
	u.Paste, u.Hide, u.Remember, u.Invalidate = func([]int64, popup.Form) {}, func() {}, func() {}, func() {}
	u.Paused = func() bool { return false }
	return u
}

// Opened is called when the popup comes up: an empty search field that has
// the keyboard, the list at its top.
func (u *UI) Opened() {
	u.search.SetText("")
	u.tag.SetText("")
	u.value.SetText("")
	u.list.Position, u.body.Position, u.facts.Position, u.sets.Position, u.aid.Position = layout.Position{}, layout.Position{}, layout.Position{}, layout.Position{}, layout.Position{}
	u.refocus, u.expect, u.shownID, u.moved = true, expected{}, 0, false
}

// Insert is the Insert key, which marks like Space. The window does not
// hand it over as a key; the program around the popup does.
func (u *UI) Insert() {
	if u.M.Listed() {
		u.M.ToggleMark()
		u.moved = true
	}
}

// letters are the capital letters that are commands on the list.
const letters = "PDTRSV"

// keys are the keys the popup takes before a field sees them, always the
// same ones: which keys reach a window is settled a frame ahead, so a key
// that counted only in one of the popup's views would be missed right after
// that view came up. Letters with Shift are commands; everything else that
// is typed is the search. On the list the arrows to the sides are the
// panel's and Del is the trash's, and the search field's caret stays at its
// end. A line that takes tags or a setting gets these three back from the
// popup; see lineKey.
var keys = func() []event.Filter {
	f := []event.Filter{
		key.Filter{Name: key.NameUpArrow, Optional: key.ModCtrl}, key.Filter{Name: key.NameDownArrow, Optional: key.ModCtrl},
		key.Filter{Name: key.NamePageUp}, key.Filter{Name: key.NamePageDown},
		key.Filter{Name: key.NameHome, Required: key.ModCtrl}, key.Filter{Name: key.NameEnd, Required: key.ModCtrl},
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameReturn, Optional: key.ModShift | key.ModCtrl}, key.Filter{Name: key.NameEnter, Optional: key.ModShift | key.ModCtrl},
		key.Filter{Name: key.NameTab, Optional: key.ModShift | key.ModCtrl},
		key.Filter{Name: key.NameLeftArrow}, key.Filter{Name: key.NameRightArrow},
		key.Filter{Name: key.NameSpace}, key.Filter{Name: key.NameDeleteForward},
	}
	for _, letter := range letters {
		f = append(f, key.Filter{Name: key.Name(string(letter)), Required: key.ModShift})
	}
	return f
}()

// withAny adds every other key, which the help takes while it is up: any key
// puts it away.
var withAny = append(keys[:len(keys):len(keys)], key.Filter{Optional: key.ModShift | key.ModCtrl | key.ModAlt | key.ModSuper})

// lineKey gives a line that takes tags or a setting the keys the popup
// took before it could see them: the arrows to the sides move its caret,
// and Del deletes what is behind it. It reports whether the line's text
// changed.
func lineKey(e *widget.Editor, k key.Event) (changed bool) {
	start, end := e.Selection()
	switch k.Name {
	case key.NameLeftArrow:
		if start != end {
			e.SetCaret(min(start, end), min(start, end))
		} else {
			e.MoveCaret(-1, -1)
		}
	case key.NameRightArrow:
		if start != end {
			e.SetCaret(max(start, end), max(start, end))
		} else {
			e.MoveCaret(1, 1)
		}
	case key.NameDeleteForward:
		return e.Delete(1) != 0
	}
	return false
}

// pressed are the keys of this frame, in their order.
func (u *UI) pressed(gtx C) (pressed []key.Event) {
	filters := keys
	if u.M.Mode == popup.Help {
		filters = withAny
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return pressed
		}
		if k, ok := ev.(key.Event); ok && k.State == key.Press {
			pressed = append(pressed, k)
		}
	}
}

// command is the letter of a key that is a command on the list, or 0.
func command(k key.Event) rune {
	if len(k.Name) == 1 && strings.Contains(letters, string(k.Name)) && k.Modifiers.Contain(key.ModShift) {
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
// It reports whether something was typed.
//
// The key of a command types its letter as well, whatever the keyboard makes
// of it (with Caps Lock on, Shift+P types a small p). That letter is taken
// out again before the search sees it. Every other capital becomes a small
// letter: the search knows no upper case, and capitals are commands. In the
// tag line there are no commands, and capitals just become small.
//
// Space is a key of both kinds. It marks the selected entry where it can't
// be meant for the search: in an empty search field, behind a space, and
// after a key that moved in the list or marked. Then its space is taken out
// like a command's letter. After a letter it is the space before the next
// word.
func (u *UI) edits(gtx C, pressed []key.Event) (typed bool) {
	m := u.M
	var e *widget.Editor
	switch {
	case m.Listed(), m.Mode == popup.Help:
		e = &u.search
	case m.Mode == popup.Tagging:
		e, u.expect = &u.tag, expected{}
	case m.Mode == popup.Settings && m.Set.Editing:
		e, u.expect = &u.value, expected{}
	default:
		// The settings' rows have no field; what is typed there goes
		// nowhere.
		u.expect = expected{}
		return false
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
	switch {
	case e == &u.value:
		if changed {
			m.SetEdit(e.Text())
		}
		return changed
	case m.Mode == popup.Help:
		// What is typed over the help puts it away, and is not typed.
		if changed {
			e.SetText(was.text)
			e.SetCaret(was.caret, was.anchor)
		}
		u.expect = expected{}
		return changed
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
			m.SetTag(e.Text())
		}
		return changed
	}
	u.marking = was.text == "" || strings.HasSuffix(was.text, " ") || u.moved
	// A command of an earlier frame whose letter comes only now: it is taken
	// out if it is all that was typed, and otherwise the typing is left alone.
	if x := u.expect; changed && x.letter != 0 {
		if gtx.Now.Sub(x.at) < 500*time.Millisecond {
			was.untype(x.letter, true)
		}
		u.expect = expected{}
	}
	for _, k := range pressed {
		letter := command(k)
		if k.Name == key.NameSpace && u.marking {
			letter = ' '
		}
		switch {
		case letter == 0:
			// Another key: a letter that was still waited for is forgotten.
			u.expect = expected{}
		case !(changed && was.untype(letter, false)):
			u.expect = expected{letter, gtx.Now}
		}
	}
	if changed && e.Text() != was.text {
		u.moved = false // typing: the next Space is the search's
		m.SetQuery(e.Text())
		if m.Query != e.Text() {
			// /? was typed: the help is up, and the search is without it.
			e.SetText(m.Query)
			e.SetCaret(e.Len(), e.Len())
		}
	}
	return changed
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

// fill puts a text into a line, the caret behind it.
func fillLine(e *widget.Editor, text string) {
	e.SetText(text)
	e.SetCaret(e.Len(), e.Len())
}

func (u *UI) key(gtx C, k key.Event) {
	m := u.M
	switch m.Mode {
	case popup.Tagging:
		switch k.Name {
		case key.NameReturn, key.NameEnter:
			m.ApplyTag()
		case key.NameTab:
			m.Complete()
			fillLine(&u.tag, m.Tag)
		case key.NameEscape:
			m.Escape()
		default:
			if lineKey(&u.tag, k) {
				m.SetTag(u.tag.Text())
			}
		}
		return
	case popup.Settings:
		u.settingsKey(k)
		return
	}
	by := 1
	if k.Name == key.NameUpArrow || k.Name == key.NamePageUp || k.Name == key.NameHome {
		by = -1
	}
	switch k.Name {
	case key.NameUpArrow, key.NameDownArrow:
		m.Move(by)
		u.moved = true
	case key.NamePageUp, key.NamePageDown:
		// The panel's content is scrolled while it is up; the list moves by
		// the arrows then.
		switch m.Mode {
		case popup.Preview:
			u.body.ScrollBy(float32(by * max(1, u.bodyRows-1)))
		case popup.Details:
			u.facts.ScrollBy(float32(by * max(1, u.facts.Position.Count-1)))
		default:
			m.Move(by * max(1, u.rows-1))
			u.moved = true
		}
	case key.NameHome, key.NameEnd:
		m.Move(by * len(m.Entries))
		u.moved = true
	case key.NameLeftArrow:
		m.Left()
	case key.NameRightArrow:
		m.Right()
	case key.NameSpace:
		if u.marking {
			m.ToggleMark()
			u.moved = true
		}
	case key.NameDeleteForward:
		m.Delete()
	case key.NameEscape:
		if m.Escape() {
			u.Hide()
		}
	case key.NameReturn, key.NameEnter:
		switch {
		case m.RunNuts():
			// /nuts turned translation on or off; the search is what it
			// was without it.
			fillLine(&u.search, m.Query)
			u.Remember()
		case k.Modifiers.Contain(key.ModCtrl):
			u.paste(popup.OneLine)
		case k.Modifiers.Contain(key.ModShift):
			u.paste(popup.PlainText)
		default:
			u.paste(popup.Whole)
		}
	case key.NameTab:
		if k.Modifiers.Contain(key.ModCtrl) {
			m.Flip()
		} else if k.Modifiers.Contain(key.ModShift) {
			m.CyclePersona()
			u.Remember()
		} else {
			m.ToggleView()
			u.Remember()
		}
	default: // a letter with Shift
		m.Command(command(k))
		switch m.Mode {
		case popup.Tagging:
			// The line has the entries' tags; typing goes on behind them.
			fillLine(&u.tag, m.Tag)
		case popup.Settings:
			u.sets.Position = layout.Position{}
		}
	}
}

// settingsKey is a key on the settings page.
func (u *UI) settingsKey(k key.Event) {
	m := u.M
	by := 1
	if k.Name == key.NameUpArrow || k.Name == key.NamePageUp || k.Name == key.NameHome {
		by = -1
	}
	was := m.Set.Editing
	if was && k.Name != key.NameReturn && k.Name != key.NameEnter && k.Name != key.NameEscape {
		// The line has the keyboard: the other keys are its own.
		if lineKey(&u.value, k) {
			m.SetEdit(u.value.Text())
		}
		return
	}
	switch k.Name {
	case key.NameUpArrow, key.NameDownArrow:
		if k.Modifiers.Contain(key.ModCtrl) {
			m.SettingsOrder(by)
		} else {
			m.SettingsMove(by)
		}
	case key.NamePageUp, key.NamePageDown, key.NameHome, key.NameEnd:
		m.SettingsMove(by * len(m.Set.Rows))
	case key.NameReturn, key.NameEnter:
		m.SettingsEnter()
		u.Remember() // the default persona is the one new copies are for
	case key.NameDeleteForward:
		m.SettingsDelete()
		u.Remember()
	case key.NameEscape:
		m.Escape()
	case "R":
		m.SettingsCommand('R')
	}
	if m.Mode != popup.Settings {
		return
	}
	if m.Set.Editing && !was {
		fillLine(&u.value, m.Set.Edit)
	}
	u.sets.ScrollTo(max(0, m.Set.Selected-3))
}

// paste pastes the marked entries, or without marks the selected one, in a
// form; unless the list is not what the search field asks for: then there
// is nothing this search has found.
func (u *UI) paste(form popup.Form) {
	if ids := u.M.Chosen(); len(ids) > 0 && !u.M.Stale() {
		u.Paste(ids, form)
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

// modifier reports whether a key is one that is held for another.
func modifier(k key.Event) bool {
	switch k.Name {
	case key.NameShift, key.NameCtrl, key.NameAlt, key.NameSuper:
		return true
	}
	return false
}

// Layout draws the popup and takes its keys.
func (u *UI) Layout(gtx C) D {
	m := u.M
	was := m.Mode
	help := was == popup.Help
	pressed := u.pressed(gtx)
	typed := u.edits(gtx, pressed)
	if help {
		// Esc or any other key goes back to the list, and does nothing else.
		for _, k := range pressed {
			typed = typed || !modifier(k)
		}
		if typed {
			m.Escape()
		}
	} else {
		for _, k := range pressed {
			u.key(gtx, k)
		}
	}
	if (m.Mode == popup.Help) != help {
		// Which keys the help takes is settled with the next frame.
		gtx.Execute(op.InvalidateCmd{})
		u.aid.Position = layout.Position{}
	}
	// Another entry, or another view of it, starts at its top.
	if e, _ := m.Current(); u.viewed.mode != m.Behind() || u.viewed.id != e.ID {
		u.viewed.mode, u.viewed.id = m.Behind(), e.ID
		u.body.Position, u.facts.Position = layout.Position{}, layout.Position{}
	}
	if !m.Panel() {
		u.PanelWant = image.Point{}
	}
	fill(gtx, u.Theme.Pal.Back, image.Rectangle{Max: gtx.Constraints.Max})
	d := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.top),
		layout.Rigid(u.Theme.rule),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			switch m.Mode {
			case popup.Help:
				return u.help(gtx)
			case popup.Settings:
				return u.settings(gtx)
			}
			// The preview and the details are in the panel's window; the
			// list stays here.
			return u.entries(gtx)
		}),
		layout.Rigid(u.Theme.rule),
		layout.Rigid(u.foot),
	)
	// The keyboard belongs to the field that is shown; a click elsewhere
	// doesn't take it away. The settings' rows have no field, and what is
	// typed there goes nowhere.
	var want event.Tag
	switch {
	case m.Listed(), m.Mode == popup.Help:
		want = &u.search
	case m.Mode == popup.Tagging:
		want = &u.tag
	case m.Mode == popup.Settings && m.Set.Editing:
		want = &u.value
	}
	if u.refocus || want != u.focused || (want != nil && !gtx.Focused(want)) {
		gtx.Execute(key.FocusCmd{Tag: want})
		u.refocus, u.focused = false, want
	}
	return d
}

// top is the first row: the search field, or the tag line, or what the
// settings ask for; and in its corner the persona.
func (u *UI) top(gtx C) D {
	t, m := u.Theme, u.M
	return band(gtx, gtx.Dp(rowTop), func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				switch {
				case m.Mode == popup.Tagging:
					return u.tagLine(gtx)
				case m.Mode == popup.Settings && m.Set.Editing:
					return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return t.label(gtx, m.Set.Label()+"   ", sizeSearch, t.Pal.Muted, face, 1)
						}),
						layout.Flexed(1, func(gtx C) D { return u.field(gtx, &u.value, m.Set.Asks, "") }),
					)
				case m.Mode == popup.Settings:
					return t.label(gtx, "Settings", sizeSearch, t.Pal.Text, face, 1)
				}
				return u.field(gtx, &u.search, "search: words  #tag  @copier  @!today  0x3f", "")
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
			return t.label(gtx, u.M.Kind(e)+"   "+popup.When(e)+"   ", sizeSearch, t.Pal.Text, face, 1)
		}),
		layout.Flexed(1, func(gtx C) D {
			tags := popup.TagLine(e)
			return t.marked(gtx, tags, sizeText, t.Pal.Muted, face, 1, m.TagMarks(tags))
		}),
	)
}

// LayoutPanel draws the panel's window: a row that says what entry it is,
// by which the window is moved with the mouse, and under it the entry whole
// or its details. The keys are the popup's: its window has the keyboard.
func (u *UI) LayoutPanel(gtx C) D {
	u.window, u.PanelWant = gtx.Constraints.Max, image.Point{}
	fill(gtx, u.Theme.Pal.Back, image.Rectangle{Max: gtx.Constraints.Max})
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			d := band(gtx, gtx.Dp(rowTop), u.heading)
			if !u.Fixed {
				defer clip.Rect(image.Rectangle{Max: d.Size}).Push(gtx.Ops).Pop()
				system.ActionInputOp(system.ActionMove).Add(gtx.Ops)
			}
			return d
		}),
		layout.Rigid(u.Theme.rule),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			if u.M.Behind() == popup.Details {
				return u.details(gtx)
			}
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
// recording is paused; over the trash, that it is the trash; and while
// translation is on, between which languages.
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
			if !u.M.Trash() || !u.M.Listed() {
				return D{}
			}
			return t.label(gtx, "trash  ·  ", sizeText, t.Pal.Attention, face, 1)
		}),
		layout.Rigid(func(gtx C) D {
			if !u.M.Translating() {
				return D{}
			}
			return t.label(gtx, popup.ShowPair(u.M.Pair)+"  ·  ", sizeText, t.Pal.Muted, face, 1)
		}),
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

// tagLine is the one line that takes tags, for the selected entry or for
// the marked ones.
func (u *UI) tagLine(gtx C) D {
	t, m := u.Theme, u.M
	what := "tag "
	if ids := m.Tagged(); len(ids) == 1 {
		what += store.Number(ids[0])
	} else {
		what += fmt.Sprintf("%d entries", len(ids))
	}
	rest, _ := m.Completion()
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return t.label(gtx, what+"   ", sizeSearch, t.Pal.Muted, face, 1)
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
		switch {
		case m.Trash() && strings.TrimSpace(m.Query) == "/trash":
			words = "The trash is empty."
		case m.Query == "" && m.Persona == "":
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
		// double click pastes that entry.
		for {
			click, ok := u.clicks[i].Update(gtx)
			if !ok {
				break
			}
			m.Select(i)
			u.shownID, u.shownAt = m.Entries[i].ID, i
			if click.NumClicks >= 2 && !m.Stale() {
				u.Paste([]int64{m.Entries[i].ID}, popup.Whole)
			}
			gtx.Execute(op.InvalidateCmd{})
		}
		d := u.clicks[i].Layout(gtx, func(gtx C) D { return u.row(gtx, m.Entries[i], i == m.Selected, height) })
		if i == m.Pins()-1 && i < len(m.Entries)-1 {
			// Under the last pinned entry: the rest of the history starts.
			line := max(1, gtx.Dp(1))
			fill(gtx, u.Theme.Pal.Muted, image.Rect(0, d.Size.Y-line, d.Size.X, d.Size.Y))
		}
		return d
	})
}

func (u *UI) row(gtx C, e store.Entry, selected bool, height int) D {
	t, m := u.Theme, u.M
	if selected {
		fill(gtx, t.Pal.Selected, image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, height)})
	}
	if m.Marked(e.ID) > 0 {
		// A marked entry has a bar at its left edge.
		fill(gtx, t.Pal.Accent, image.Rect(0, 0, gtx.Dp(5), height))
	}
	line := shorten(m.Line(e))
	return band(gtx, height, func(gtx C) D {
		if !m.Columns {
			// The plain view: the content and nothing else; of a pinned
			// entry, that it is one.
			content := func(gtx C) D { return t.marked(gtx, line, sizeText, t.Pal.Text, face, 1, m.MarksIn(e, line)) }
			if !e.Pinned() {
				return content(gtx)
			}
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Flexed(1, content),
				layout.Rigid(layout.Spacer{Width: edge}.Layout),
				layout.Rigid(func(gtx C) D { return t.label(gtx, "#"+store.PinTag, sizeSmall, t.Pal.Muted, face, 1) }),
			)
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
							cell(96, m.Kind(e), t.Pal.kind(e), font.Font{Typeface: face}),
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

// factsKey is what the details were measured for.
type factsKey struct {
	id     int64
	hidden bool // a secret is: shown for real its lines are other lines
	rows   int
	width  int
	max    image.Point
}

// details lists the selected entry's particulars, in the panel. It says how
// large the panel's window should be for them, as PanelWant: as wide as the
// narrowest preview, and as high as they are.
func (u *UI) details(gtx C) D {
	e, ok := u.M.Current()
	if !ok {
		return D{Size: gtx.Constraints.Max}
	}
	rows := u.M.Details(e)
	inset := layout.UniformInset(edge)
	if u.PanelMax != (image.Point{}) {
		// What the window has around the details, and the room they may
		// ask for.
		around := u.window.Sub(gtx.Constraints.Max).Add(image.Pt(2*gtx.Dp(edge), 2*gtx.Dp(edge)))
		width := min(gtx.Dp(previewLeast), u.PanelMax.X)
		if k := (factsKey{e.ID, u.M.Hidden(e), len(rows), width, u.PanelMax}); k != u.factsFor {
			m := op.Record(gtx.Ops)
			gtx := gtx
			gtx.Constraints = layout.Constraints{Max: image.Pt(width-around.X, 1<<20)}
			height := 0
			for i := 0; i < len(rows) && height < u.PanelMax.Y; i++ {
				height += u.fact(gtx, rows[i]).Size.Y
			}
			m.Stop()
			u.factsFor, u.factsWant = k, image.Pt(width, min(height+around.Y, u.PanelMax.Y))
		}
		u.PanelWant = u.factsWant
	}
	return inset.Layout(gtx, func(gtx C) D {
		return u.facts.Layout(gtx, len(rows), func(gtx C, i int) D { return u.fact(gtx, rows[i]) })
	})
}

// factsBeside is the least width at which a line of the details has its
// value beside its name; in a narrower panel the value is under it.
const factsBeside = unit.Dp(280)

// fact is one line of the details: what it is, and its value, beside it or,
// in a narrow panel, under it.
func (u *UI) fact(gtx C, row popup.Detail) D {
	t := u.Theme
	value := func(gtx C) D {
		// The search looks into the window's title, the tags and what is
		// written in a picture, so what it found there is marked.
		value := shorten(row.Value)
		var marks []popup.Mark
		switch {
		case row.Name == "Window" || row.Written:
			marks = u.M.Marks(value)
		case row.Name == "Tags":
			marks = u.M.TagMarks(value)
		}
		return t.marked(gtx, value, sizeText, t.Pal.Text, face, 4, marks)
	}
	return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
		if gtx.Constraints.Max.X < gtx.Dp(factsBeside) {
			if row.Name == "" {
				return value(gtx) // one more line of the value above
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return t.label(gtx, row.Name, sizeText, t.Pal.Muted, face, 1) }),
				layout.Rigid(value),
			)
		}
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(96), gtx.Dp(96)
				return t.label(gtx, row.Name, sizeText, t.Pal.Muted, face, 1)
			}),
			layout.Flexed(1, value),
		)
	})
}

// help is the help over the list: the keys, and how to search.
func (u *UI) help(gtx C) D {
	t := u.Theme
	column := func(title string, lines [][2]string, left unit.Dp) layout.Widget {
		return func(gtx C) D {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
						return t.written(gtx, title, sizeText, t.Pal.Text, font.Font{Typeface: face, Weight: font.Bold}, 1)
					})
				}),
			}
			for _, l := range lines {
				children = append(children, layout.Rigid(func(gtx C) D {
					if l[0] == "" && l[1] == "" {
						return layout.Spacer{Height: 10}.Layout(gtx)
					}
					return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(left), gtx.Dp(left)
								return t.label(gtx, l[0], sizeSmall, t.Pal.Text, mono, 1)
							}),
							layout.Flexed(1, func(gtx C) D { return t.label(gtx, l[1], sizeSmall, t.Pal.Muted, face, 2) }),
						)
					})
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}
	}
	k, s := u.M.Help()
	keys, search := column("Keys", k, 150), column("Search", s, 170)
	return layout.UniformInset(edge).Layout(gtx, func(gtx C) D {
		if gtx.Constraints.Max.X < gtx.Dp(760) {
			// A narrow popup: one under the other, and the wheel moves it.
			return u.aid.Layout(gtx, 2, func(gtx C, i int) D {
				if i == 0 {
					return layout.Inset{Bottom: 14}.Layout(gtx, keys)
				}
				return search(gtx)
			})
		}
		return u.aid.Layout(gtx, 1, func(gtx C, i int) D {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, keys),
				layout.Rigid(layout.Spacer{Width: 2 * edge}.Layout),
				layout.Flexed(1, search),
			)
		})
	})
}

// settings is the settings page: a row for each setting, and under the
// rows the recovery words while they are shown.
func (u *UI) settings(gtx C) D {
	t, p := u.Theme, &u.M.Set
	height := gtx.Dp(rowPlain)
	n := len(p.Rows)
	if p.Words != nil {
		n++
	}
	return u.sets.Layout(gtx, n, func(gtx C, i int) D {
		if i == len(p.Rows) {
			return u.words(gtx)
		}
		row := p.Rows[i]
		if i == p.Selected {
			fill(gtx, t.Pal.Selected, image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, height)})
		}
		d := band(gtx, height, func(gtx C) D {
			return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(220), gtx.Dp(220)
					return t.label(gtx, row.Name, sizeText, t.Pal.Text, face, 1)
				}),
				layout.Flexed(1, func(gtx C) D { return t.label(gtx, row.Value, sizeText, t.Pal.Muted, face, 1) }),
			)
		})
		if row.Is == popup.SetNewPersona {
			// Under the personas: the rest of the settings.
			line := max(1, gtx.Dp(1))
			fill(gtx, t.Pal.Line, image.Rect(0, d.Size.Y-line, d.Size.X, d.Size.Y))
		}
		return d
	})
}

// words are the 24 recovery words, six to a line, as nclip recovery prints
// them.
func (u *UI) words(gtx C) D {
	t := u.Theme
	words := u.M.Set.Words
	var lines []layout.FlexChild
	for at := 0; at < len(words); at += 6 {
		line := strings.Join(words[at:min(at+6, len(words))], " ")
		lines = append(lines, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D { return t.label(gtx, line, sizeText, t.Pal.Text, mono, 1) })
		}))
	}
	lines = append(lines, layout.Rigid(func(gtx C) D {
		return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
			return t.label(gtx, "Whoever has these words can open your history. They are the key, in plain text.", sizeSmall, t.Pal.Attention, face, 2)
		})
	}))
	return layout.Inset{Left: edge, Right: edge, Top: 10, Bottom: 10}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, lines...)
	})
}

// foot is the last row: what the keys do here, or what was done, or what
// is wrong; and where in the list the selection is.
func (u *UI) foot(gtx C) D {
	t, m := u.Theme, u.M
	words, c := "", t.Pal.Muted
	switch {
	case m.Note != "":
		words, c = m.Note, t.Pal.Attention
	case m.Done != "":
		words, c = m.Done, t.Pal.Text
	case m.Listed() && m.NutsHint() != "":
		words = m.NutsHint()
	case m.Mode == popup.Tagging:
		if _, offers := m.Completion(); len(offers) > 0 {
			words = "#" + strings.Join(offers, "  #") + "      "
		}
		words += "Tab complete   Enter save   Esc cancel"
	case m.Mode == popup.Help:
		words = "Esc or any other key goes back"
	case m.Mode == popup.Settings && m.Set.Editing:
		words = "Enter save   Esc cancel"
	case m.Mode == popup.Settings:
		words = m.Set.Row().Hint + "   Esc back"
	case m.Trash():
		words = "Shift+R restore   Del delete for good   Space mark   ← details   → preview   /? help"
	default:
		words = "Enter paste   ← details   → preview   Space mark   Shift+T tag   Del trash   Shift+S settings   /? help"
	}
	where := ""
	if m.Mode == popup.Settings || m.Mode == popup.Help {
	} else if len(m.Entries) > 0 {
		where = fmt.Sprintf("%d of %d", m.Selected+1, len(m.Entries))
		if m.More() {
			where += "+"
		}
		if n := m.MarkedCount(); n > 0 {
			where = fmt.Sprintf("%d marked   %s", n, where)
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
