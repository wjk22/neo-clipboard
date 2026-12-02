package ui

import (
	"fmt"
	"image"
	"strings"
	"time"
	"unicode"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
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
	Hide       func()            // Esc on the list
	Remember   func()            // the view or the persona changed
	Invalidate func()            // draw again: a picture has been read
	Paused     func() bool       // recording is paused

	search, tag widget.Editor
	list, body  layout.List
	clicks      []widget.Clickable

	refocus   bool      // give the keyboard back to the field
	swallow   bool      // a command was given, and its letter will still arrive as typed text
	swallowed time.Time // when that command was given
	shownID   int64     // the selection at the last frame, to keep it in view when it moves
	shownAt   int
	rows      int // how many rows of the list fit
	bodyRows  int // how many lines of the preview fit

	text    shownText
	pics    pictures
	focused event.Tag
}

// New makes the popup's window content for a model.
func New(m *popup.Model, t *Theme) *UI {
	u := &UI{M: m, Theme: t}
	u.search.SingleLine, u.tag.SingleLine = true, true
	u.list.Axis, u.body.Axis = layout.Vertical, layout.Vertical
	u.Paste, u.Hide, u.Remember, u.Invalidate = func(store.Entry) {}, func() {}, func() {}, func() {}
	u.Paused = func() bool { return false }
	return u
}

// Opened is called when the popup comes up: an empty search field that has
// the keyboard, the list at its top.
func (u *UI) Opened() {
	u.search.SetText("")
	u.tag.SetText("")
	u.list.Position, u.body.Position = layout.Position{}, layout.Position{}
	u.refocus, u.swallow, u.shownID = true, false, 0
}

// The keys the popup takes before the search field sees them. Letters with
// Shift are commands; everything else that is typed is the search.
var keys = func() []event.Filter {
	f := []event.Filter{
		key.Filter{Name: key.NameUpArrow}, key.Filter{Name: key.NameDownArrow},
		key.Filter{Name: key.NamePageUp}, key.Filter{Name: key.NamePageDown},
		key.Filter{Name: key.NameHome, Required: key.ModCtrl}, key.Filter{Name: key.NameEnd, Required: key.ModCtrl},
		key.Filter{Name: key.NameEscape}, key.Filter{Name: key.NameReturn}, key.Filter{Name: key.NameEnter},
		key.Filter{Name: key.NameTab, Optional: key.ModShift},
	}
	for _, letter := range "PDTR" {
		f = append(f, key.Filter{Name: key.Name(string(letter)), Required: key.ModShift})
	}
	return f
}()

func (u *UI) keys(gtx C) {
	for {
		ev, ok := gtx.Event(keys...)
		if !ok {
			return
		}
		if k, ok := ev.(key.Event); ok && k.State == key.Press {
			u.key(gtx, k)
		}
	}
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
		if m.Mode == popup.Preview {
			u.body.ScrollBy(float32(by * max(1, u.bodyRows-1)))
		} else {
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
		if e, ok := m.Current(); ok {
			u.Paste(e)
		}
	case key.NameTab:
		if k.Modifiers.Contain(key.ModShift) {
			m.CyclePersona()
			u.Remember()
		} else if m.Mode == popup.List {
			m.ToggleView()
			u.Remember()
		}
	default: // P, D, T or R with Shift
		m.Command(rune(k.Name[0]))
		// The key's letter follows as typed text. It reaches the field that
		// has the keyboard after the command; the preview and the details
		// have none, and there it is lost by itself.
		u.swallow, u.swallowed = m.Mode == popup.List || m.Mode == popup.Tagging, gtx.Now
		if m.Mode == popup.Tagging {
			u.tag.SetText("")
		}
	}
}

// typed takes what was typed into a field. The letter of a command that was
// just given is taken out again, whatever the keyboard made of it (with Caps
// Lock on, Shift+P types a small p). Every other capital becomes a small
// letter: the search knows no upper case, and capitals are commands.
func (u *UI) typed(gtx C, e *widget.Editor) (text string, changed bool) {
	for {
		ev, ok := e.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.ChangeEvent); ok {
			changed = true
		}
	}
	if !changed {
		return e.Text(), false
	}
	text = e.Text()
	r := []rune(text)
	_, caret := e.Selection()
	if u.swallow && gtx.Now.Sub(u.swallowed) < 500*time.Millisecond && caret > 0 && caret <= len(r) {
		r = append(r[:caret-1], r[caret:]...)
		caret--
		e.SetText(string(r))
		e.SetCaret(caret, caret)
		text = string(r)
	}
	u.swallow = false
	if lower := strings.ToLower(string(r)); lower != text {
		e.SetText(lower)
		caret = min(caret, e.Len())
		e.SetCaret(caret, caret)
		text = lower
	}
	return text, true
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
	u.keys(gtx)
	fill(gtx, u.Theme.Pal.Back, image.Rectangle{Max: gtx.Constraints.Max})
	d := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.top),
		layout.Rigid(u.Theme.rule),
		layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			switch u.M.Behind() {
			case popup.Preview:
				return u.preview(gtx)
			case popup.Details:
				return u.details(gtx)
			}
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

// top is the first row: the search field, or the tag line, or what entry the
// preview and the details show; and in its corner the persona.
func (u *UI) top(gtx C) D {
	t, m := u.Theme, u.M
	return band(gtx, gtx.Dp(rowTop), func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				switch {
				case m.Mode == popup.Tagging:
					return u.tagLine(gtx)
				case m.Mode == popup.List:
					text, changed := u.typed(gtx, &u.search)
					if changed {
						m.SetQuery(text)
					}
					return u.field(gtx, &u.search, "search: words  #tag  @copier  @!today  0x3f", "")
				}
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
			}),
			layout.Rigid(layout.Spacer{Width: edge}.Layout),
			layout.Rigid(u.corner),
		)
	})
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
	if text, changed := u.typed(gtx, &u.tag); changed {
		m.SetTag(text)
	}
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
				u.Paste(m.Entries[i])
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
			return t.marked(gtx, line, sizeText, t.Pal.Text, face, 1, m.Marks(line))
		}
		// The two columns: the content on two lines, and beside it, always
		// as wide, the number, the type and the time over the tags.
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D { return t.marked(gtx, line, sizeText, t.Pal.Text, face, 2, m.Marks(line)) }),
			layout.Rigid(layout.Spacer{Width: edge}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(rightWidth), gtx.Dp(rightWidth)
				cell := func(width unit.Dp, s string, tf font.Typeface) layout.FlexChild {
					return layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(width), gtx.Dp(width)
						return t.label(gtx, s, sizeSmall, t.Pal.Muted, tf, 1)
					})
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
							cell(54, store.Number(e.ID), mono), cell(96, e.KindLabel(), face), cell(142, popup.When(e), face))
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
		return u.body.Layout(gtx, len(rows), func(gtx C, i int) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X, gtx.Constraints.Max.X = gtx.Dp(96), gtx.Dp(96)
						return t.label(gtx, rows[i].Name, sizeText, t.Pal.Muted, face, 1)
					}),
					layout.Flexed(1, func(gtx C) D {
						// The search looks into the window's title and the
						// tags, so what it found there is marked.
						value := shorten(rows[i].Value)
						var marks []popup.Mark
						switch rows[i].Name {
						case "Window":
							marks = u.M.Marks(value)
						case "Tags":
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
		words += "Tab complete   Enter tag   Esc cancel"
	case m.Mode == popup.List:
		words = "Enter paste   Tab view   Shift+Tab persona   Shift+P preview   Shift+D details   Shift+T tag   Shift+R reveal   Esc close"
	default:
		words = "↑ ↓ previous, next   Enter paste   Shift+P preview   Shift+D details   Shift+T tag   Shift+R reveal   Esc back"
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
