package ui

import (
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"sync"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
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
	columns int
	lines   []Line
	code    bool
}

// preview shows the selected entry whole: a text with its syntax coloured, a
// picture at its full size, or as large as fits.
func (u *UI) preview(gtx C) D {
	e, ok := u.M.Current()
	if !ok {
		return D{Size: gtx.Constraints.Max}
	}
	if e.Kind == store.Picture {
		return u.picture(gtx, e)
	}
	t := u.Theme
	return layout.Inset{Left: edge, Right: edge, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		// One character of the code font, to know how many fit in a line.
		m := op.Record(gtx.Ops)
		gtx0 := gtx
		gtx0.Constraints.Min = image.Point{}
		ten := t.label(gtx0, "MMMMMMMMMM", sizeCode, t.Pal.Text, mono, 1)
		m.Stop()
		columns := gtx.Constraints.Max.X * 10 / max(1, ten.Size.X)
		u.bodyRows = max(1, gtx.Constraints.Max.Y/max(1, ten.Size.Y))

		text := u.M.Text(e)
		if s := &u.text; s.id != e.ID || s.text != text || s.dark != t.Dark || (s.code && s.columns != columns) {
			if s.id != e.ID {
				u.body.Position = layout.Position{}
			}
			*s = shownText{id: e.ID, text: text, dark: t.Dark, columns: columns}
			if s.lines, s.code = Highlight(text, t.Dark); s.code {
				s.lines = Wrap(s.lines, columns)
			}
		}
		lines, code := u.text.lines, u.text.code
		return u.body.Layout(gtx, len(lines), func(gtx C, i int) D {
			gtx.Constraints.Min = image.Point{}
			if !code {
				// Ordinary writing wraps at words, in the ordinary font.
				line := spanText(lines[i])
				d := t.marked(gtx, line, sizeText, t.Pal.Text, face, 0, u.M.Marks(line))
				d.Size.Y = max(d.Size.Y, ten.Size.Y)
				return d
			}
			// A line of code is drawn piece by piece, each in its colour;
			// what the search found in the line is marked in each piece.
			marks := u.M.Marks(spanText(lines[i]))
			x, at := 0, 0
			for _, s := range lines[i] {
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
			return D{Size: image.Pt(x, ten.Size.Y)}
		})
	})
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
	// This one, and the ones the arrows lead to.
	ids := []int64{e.ID}
	pic := u.pics.get(e, m.Store.Path(e), u.Invalidate)
	for _, i := range []int{m.Selected - 1, m.Selected + 1} {
		if i >= 0 && i < len(m.Entries) && m.Entries[i].Kind == store.Picture {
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
