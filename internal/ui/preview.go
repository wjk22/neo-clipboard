package ui

import (
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/image/draw"

	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// shownText is the preview's text, made ready once for the entry, the
// palette and the width it was made for.
type shownText struct {
	id      int64
	text    string
	dark    bool
	raw     []Line // as Highlight gives them
	code    bool
	columns int
	lines   []Line // code: raw, wrapped at so many columns
	told    string // the translation under it, as popup.Translation gave it
	extra   []Line // and its lines: an empty one, the way, the translation

	fitFor image.Point // the room the text was measured for
	fit    image.Point // the room it wants of that
}

// The preview's window is not narrower than this where it has the room:
// the row above the content says what entry it is.
const previewLeast = unit.Dp(600)

// Writing makes the preview's window no wider than this, where its lines are
// still good to read; a longer line wraps. Code takes the width it has.
const previewProse = unit.Dp(880)

// preview shows the selected entry whole: a text with its syntax coloured, a
// picture at its full size, or as large as fits. A secret picture is not
// shown until Shift+V shows it. While translation is on, a text has its
// translation under it.
//
// It also says how large the window should be for what it shows, as
// PanelWant: a short line wants a small window.
func (u *UI) preview(gtx C) D {
	e, ok := u.M.Current()
	if !ok {
		return D{Size: gtx.Constraints.Max}
	}
	t := u.Theme
	// What the window has around the preview, and the room the preview may
	// ask for.
	around := u.window.Sub(gtx.Constraints.Max)
	room := u.PanelMax.Sub(around)
	want := func(content image.Point) {
		if u.PanelMax == (image.Point{}) {
			return
		}
		w := max(content.X+around.X, gtx.Dp(previewLeast))
		u.PanelWant = image.Pt(min(w, u.PanelMax.X), min(content.Y+around.Y, u.PanelMax.Y))
	}
	if e.Kind == store.Picture {
		edge := 2 * gtx.Dp(8)
		if u.M.Hidden(e) {
			return layout.Center.Layout(gtx, func(gtx C) D {
				d := t.label(gtx, "A secret picture. Shift+V shows it.", sizeText, t.Pal.Muted, face, 1)
				want(d.Size.Add(image.Pt(edge, 6*d.Size.Y)))
				return d
			})
		}
		// One pixel of the picture on one pixel of the screen, or as much
		// smaller as the room asks.
		if w, h := e.Width, e.Height; w > 0 && h > 0 {
			scale := min(1, float64(max(1, room.X-edge))/float64(w), float64(max(1, room.Y-edge))/float64(h))
			want(image.Pt(int(float64(w)*scale)+edge, int(float64(h)*scale)+edge))
		} else {
			want(room)
		}
		return u.picture(gtx, e)
	}
	inset := layout.Inset{Left: edge, Right: edge, Top: 8, Bottom: 8}
	return inset.Layout(gtx, func(gtx C) D {
		// One character of the code font, to know how many fit in a line.
		m := op.Record(gtx.Ops)
		gtx0 := gtx
		gtx0.Constraints.Min = image.Point{}
		ten := t.label(gtx0, "MMMMMMMMMM", sizeCode, t.Pal.Text, mono, 1)
		m.Stop()
		columns := gtx.Constraints.Max.X * 10 / max(1, ten.Size.X)
		u.bodyRows = max(1, gtx.Constraints.Max.Y/max(1, ten.Size.Y))

		text := u.M.Text(e)
		s := &u.text
		if s.id != e.ID || s.text != text || s.dark != t.Dark {
			*s = shownText{id: e.ID, text: text, dark: t.Dark}
			s.raw, s.code = Highlight(text, t.Dark)
			s.lines = s.raw
		}
		if s.code && s.columns != columns {
			s.lines, s.columns = Wrap(s.raw, columns), columns
		}
		tr, translated := u.M.Translation(e)
		if told := tr.Way + "\x00" + tr.Note + "\x00" + tr.Text; told != s.told || translated != (s.extra != nil) {
			s.told, s.extra, s.fitFor = told, nil, image.Point{}
			if translated {
				s.extra = translationLines(tr)
			}
		}
		padding := image.Pt(gtx.Dp(inset.Left+inset.Right), gtx.Dp(inset.Top+inset.Bottom))
		if within := room.Sub(padding); u.PanelMax != (image.Point{}) {
			if !s.code {
				within.X = min(within.X, gtx.Dp(previewProse))
			}
			if s.fitFor != within {
				s.fitFor, s.fit = within, u.measure(gtx0, e, s, within, ten.Size)
			}
			want(s.fit.Add(padding))
		}
		return u.body.Layout(gtx, len(s.lines)+len(s.extra), func(gtx C, i int) D {
			gtx.Constraints.Min = image.Point{}
			if j := i - len(s.lines); j >= 0 {
				return u.told(gtx, s.extra[j], j == 1, ten.Size.Y)
			}
			return u.line(gtx, e, s.lines[i], s.code, ten.Size.Y)
		})
	})
}

// translationLines are the lines under a text that has a translation: an
// empty one, the one that says which way it went or why there is none, and
// the translation.
func translationLines(tr popup.Shown) []Line {
	said := tr.Note
	if tr.Way != "" {
		said = tr.Way + "      Ctrl+Tab the other way"
	}
	lines := []Line{{}, {{Text: said}}}
	if tr.Text != "" {
		for _, l := range strings.Split(tr.Text, "\n") {
			lines = append(lines, Line{{Text: strings.TrimRight(l, "\r")}})
		}
	}
	return lines
}

// told draws a line under the text: the one that says the way in the
// muted colour, and the translation as ordinary writing. Nothing in it is
// marked: the search does not look into a translation.
func (u *UI) told(gtx C, l Line, way bool, height int) D {
	c := u.Theme.Pal.Text
	if way {
		c = u.Theme.Pal.Muted
	}
	d := u.Theme.marked(gtx, spanText(l), sizeText, c, face, 0, nil)
	d.Size.Y = max(d.Size.Y, height)
	return d
}

// line draws one line of the preview's text.
func (u *UI) line(gtx C, e store.Entry, l Line, code bool, height int) D {
	t := u.Theme
	if !code {
		// Ordinary writing wraps at words, in the ordinary font.
		line := spanText(l)
		d := t.marked(gtx, line, sizeText, t.Pal.Text, face, 0, u.M.MarksIn(e, line))
		d.Size.Y = max(d.Size.Y, height)
		return d
	}
	// A line of code is drawn piece by piece, each in its colour; what the
	// search found in the line is marked in each piece.
	marks := u.M.MarksIn(e, spanText(l))
	x, at := 0, 0
	for _, s := range l {
		c := s.Color
		if c.A == 0 {
			c = t.Pal.Text
		}
		n := utf8.RuneCountInString(s.Text)
		var mine []popup.Mark
		for _, m := range marks {
			if m.From < at+n && m.To > at {
				mine = append(mine, popup.Mark{From: max(m.From, at) - at, To: min(m.To, at+n) - at})
			}
		}
		stack := op.Offset(image.Pt(x, 0)).Push(gtx.Ops)
		x += t.marked(gtx, s.Text, sizeCode, c, mono, 1, mine).Size.X
		stack.Pop()
		at += n
	}
	return D{Size: image.Pt(x, height)}
}

// measure is the room a text wants of the room it may have: as wide as its
// widest line, as high as its lines. Lines are laid out as they will be
// drawn, down to the last that the room has place for; of those below, the
// one with the most letters is.
func (u *UI) measure(gtx C, e store.Entry, s *shownText, room image.Point, ten image.Point) image.Point {
	lines := s.raw
	if s.code {
		lines = Wrap(s.raw, room.X*10/max(1, ten.X))
	}
	m := op.Record(gtx.Ops)
	defer m.Stop()
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(1, room.X), 1<<20)}
	size := image.Point{}
	i, longest, letters := 0, -1, 0
	for ; i < len(lines) && size.Y < room.Y; i++ {
		d := u.line(gtx, e, lines[i], s.code, ten.Y)
		size.X, size.Y = max(size.X, d.Size.X), size.Y+d.Size.Y
		letters = max(letters, utf8.RuneCountInString(spanText(lines[i])))
	}
	for ; i < len(lines); i++ {
		if n := utf8.RuneCountInString(spanText(lines[i])); n > letters {
			longest, letters = i, n
		}
	}
	if longest >= 0 {
		size.X = max(size.X, u.line(gtx, e, lines[longest], s.code, ten.Y).Size.X)
	}
	if s.code {
		// As many columns as the longest line has, whatever the rounding.
		size.X = max(size.X, (letters*ten.X+9)/10)
	}
	for j := 0; j < len(s.extra) && size.Y < room.Y; j++ {
		d := u.told(gtx, s.extra[j], j == 1, ten.Y)
		size.X, size.Y = max(size.X, d.Size.X), size.Y+d.Size.Y
	}
	return image.Pt(min(size.X+2, room.X), min(size.Y, room.Y))
}

func spanText(l Line) string {
	if len(l) == 1 {
		return l[0].Text
	}
	s := ""
	for _, span := range l {
		s += span.Text
	}
	return s
}

// A picture, read from its file.
type picture struct {
	op   paint.ImageOp
	err  error
	done bool
}

// pictures holds the pictures of the entry in the preview and its
// neighbours, so that flipping to the next one shows it at once.
type pictures struct {
	mu   sync.Mutex
	held map[int64]*picture
}

// largest is the most pixels along one side a picture is drawn with; a
// larger one is made smaller first, as graphics cards refuse it.
const largest = 8192

// get returns an entry's picture, and starts reading it if it is not there.
func (p *pictures) get(e store.Entry, file string, ready func()) picture {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pic, ok := p.held[e.ID]; ok {
		return *pic
	}
	if p.held == nil {
		p.held = map[int64]*picture{}
	}
	pic := &picture{}
	p.held[e.ID] = pic
	go func() {
		img, err := read(file)
		p.mu.Lock()
		if err != nil {
			pic.err = err
		} else {
			pic.op = paint.NewImageOp(img)
		}
		pic.done = true
		p.mu.Unlock()
		ready()
	}()
	return *pic
}

// keep drops every picture but those of the given entries.
func (p *pictures) keep(ids ...int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id := range p.held {
		wanted := false
		for _, k := range ids {
			wanted = wanted || k == id
		}
		if !wanted {
			delete(p.held, id)
		}
	}
}

func read(file string) (image.Image, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	if b := img.Bounds(); b.Dx() > largest || b.Dy() > largest {
		scale := float64(largest) / float64(max(b.Dx(), b.Dy()))
		small := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(b.Dx())*scale)), max(1, int(float64(b.Dy())*scale))))
		draw.ApproxBiLinear.Scale(small, small.Bounds(), img, b, draw.Src, nil)
		img = small
	}
	return img, nil
}

func (u *UI) picture(gtx C, e store.Entry) D {
	t, m := u.Theme, u.M
	// This one, and the ones the arrows lead to. Not a secret one among
	// them: its file is read while Shift+V shows it.
	ids := []int64{e.ID}
	pic := u.pics.get(e, m.Store.Path(e), u.Invalidate)
	for _, i := range []int{m.Selected - 1, m.Selected + 1} {
		if i >= 0 && i < len(m.Entries) && m.Entries[i].Kind == store.Picture && !m.Hidden(m.Entries[i]) {
			u.pics.get(m.Entries[i], m.Store.Path(m.Entries[i]), u.Invalidate)
			ids = append(ids, m.Entries[i].ID)
		}
	}
	u.pics.keep(ids...)
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		return layout.Center.Layout(gtx, func(gtx C) D {
			switch {
			case !pic.done:
				return D{}
			case pic.err != nil:
				return t.label(gtx, "This picture can't be shown: "+pic.err.Error(), sizeText, t.Pal.Muted, face, 2)
			}
			// One pixel of the picture on one pixel of the screen, unless it
			// has to shrink to fit.
			return widget.Image{Src: pic.op, Fit: widget.ScaleDown, Scale: 1 / gtx.Metric.PxPerDp}.Layout(gtx)
		})
	})
}
