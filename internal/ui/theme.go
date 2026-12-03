// Package ui draws the popup with Gio and hands its keys to the model in
// internal/popup. It knows no window: the program around it gives it frames
// to draw into, so it runs, and is tested, on any system.
package ui

import (
	"image"
	"image/color"
	"runtime"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/image/math/fixed"

	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

// Palette is the popup's colours.
type Palette struct {
	Back      color.NRGBA // the window
	Text      color.NRGBA
	Muted     color.NRGBA // numbers, dates, tags, hints
	Faint     color.NRGBA // what is only offered: a completion, the empty field's words
	Selected  color.NRGBA // the selected row
	Line      color.NRGBA // the rules between the parts
	Accent    color.NRGBA // the persona in the corner
	Attention color.NRGBA // a query that can't be read, paused
	Mark      color.NRGBA // the marker on what the search found
	MarkText  color.NRGBA // the text on the marker

	// The type word in the two-column view; "text" has the colour of what
	// stands beside it.
	Picture, Link, File, Secret color.NRGBA
}

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

// The two palettes; Windows' dark or light setting picks one.
var (
	Dark = Palette{
		Back: rgb(0x1f2023), Text: rgb(0xe8e8e8), Muted: rgb(0x9da3ab), Faint: rgb(0x6c7178),
		Selected: rgb(0x2d4a73), Line: rgb(0x34373c), Accent: rgb(0x6cb0ff), Attention: rgb(0xe5a84b),
		Mark: rgb(0xf7d038), MarkText: rgb(0x1c1c1c),
		Picture: rgb(0xc58bd9), Link: rgb(0x71d5d5), File: rgb(0x88bfe0), Secret: rgb(0xcd7c70),
	}
	Light = Palette{
		Back: rgb(0xffffff), Text: rgb(0x1c1c1c), Muted: rgb(0x5d636b), Faint: rgb(0x9aa0a8),
		Selected: rgb(0xd4e5fc), Line: rgb(0xe2e4e8), Accent: rgb(0x1764c8), Attention: rgb(0xa35a00),
		Mark: rgb(0xffe14a), MarkText: rgb(0x1c1c1c),
		Picture: rgb(0x8e44ad), Link: rgb(0x177e7e), File: rgb(0x2f6ea5), Secret: rgb(0xb04a3c),
	}
)

// kind is the colour of an entry's type word in the two-column view:
// magenta for a picture, cyan for a link, blue for a file, red for a secret.
func (p Palette) kind(e store.Entry) color.NRGBA {
	switch e.Kind {
	case store.Picture:
		return p.Picture
	case store.Link:
		return p.Link
	case store.File:
		return p.File
	case store.Secret:
		return p.Secret
	}
	return p.Muted
}

// Theme is how the popup looks.
type Theme struct {
	Shaper *text.Shaper
	Pal    Palette
	Dark   bool
}

// The typefaces: the system's own first, which on Linux are those KDE comes
// with, and Go's as what is always there.
var face, mono = func() (font.Typeface, font.Typeface) {
	if runtime.GOOS == "darwin" {
		return ".AppleSystemUIFont, SF Pro Text, Helvetica Neue, Go", "SF Mono, Menlo, Go Mono"
	}
	if runtime.GOOS == "linux" {
		return "Noto Sans, DejaVu Sans, Go", "Hack, Noto Sans Mono, DejaVu Sans Mono, Go Mono"
	}
	return "Segoe UI, Go", "Cascadia Mono, Consolas, Go Mono"
}()

// Text sizes and row heights.
const (
	sizeText   = unit.Sp(14)
	sizeSearch = unit.Sp(16)
	sizeSmall  = unit.Sp(12)
	sizeCode   = unit.Sp(13)

	rowPlain   = unit.Dp(30)
	rowColumns = unit.Dp(50)
	rowTop     = unit.Dp(46)
	rowFoot    = unit.Dp(28)
	edge       = unit.Dp(14)
	rightWidth = unit.Dp(292) // the fixed right column of the two-column view
)

// NewShaper loads the fonts: Go's, which are part of the program, and the
// computer's own. Reading the computer's fonts takes a moment the first
// time, so nclipd does it before the popup is first asked for.
func NewShaper() *text.Shaper {
	return text.NewShaper(text.WithCollection(gofont.Collection()))
}

// SetDark picks the palette.
func (t *Theme) SetDark(dark bool) {
	t.Dark, t.Pal = dark, Light
	if dark {
		t.Pal = Dark
	}
}

// fill paints a rectangle.
func fill(gtx C, c color.NRGBA, r image.Rectangle) {
	defer clip.Rect(r).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

func ink(gtx C, c color.NRGBA) op.CallOp {
	m := op.Record(gtx.Ops)
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	return m.Stop()
}

// label draws text on at most so many lines, cut with an ellipsis.
func (t *Theme) label(gtx C, s string, size unit.Sp, c color.NRGBA, tf font.Typeface, lines int) D {
	return t.written(gtx, s, size, c, font.Font{Typeface: tf}, lines)
}

// written is label for any font: a bold one, for one.
func (t *Theme) written(gtx C, s string, size unit.Sp, c color.NRGBA, f font.Font, lines int) D {
	l := widget.Label{MaxLines: lines, Truncator: "…"}
	return l.Layout(gtx, t.Shaper, f, size, s, ink(gtx, c))
}

// marked draws text as label does, with the marker's yellow behind the
// stretches the search found and the text on them in the marker's ink.
func (t *Theme) marked(gtx C, s string, size unit.Sp, c color.NRGBA, tf font.Typeface, lines int, marks []popup.Mark) D {
	d := t.label(gtx, s, size, c, tf, lines)
	if len(marks) == 0 {
		return d
	}
	rects := t.markRects(gtx, s, size, tf, lines, marks)
	if len(rects) == 0 {
		return d
	}
	m := op.Record(gtx.Ops)
	t.label(gtx, s, size, t.Pal.MarkText, tf, lines)
	inked := m.Stop()
	for _, r := range rects {
		fill(gtx, t.Pal.Mark, r)
		stack := clip.Rect(r).Push(gtx.Ops)
		inked.Add(gtx.Ops)
		stack.Pop()
	}
	return d
}

// markRects is where the marked stretches of a text are once label has laid
// it out: one rectangle for each stretch on each line it is on. What label
// cuts off has none.
func (t *Theme) markRects(gtx C, s string, size unit.Sp, tf font.Typeface, lines int, marks []popup.Mark) []image.Rectangle {
	// The same layout as widget.Label's, so that the glyphs are where it
	// draws them.
	t.Shaper.LayoutString(text.Parameters{
		Font: font.Font{Typeface: tf}, PxPerEm: fixed.I(gtx.Sp(size)),
		MaxLines: lines, Truncator: "…",
		MaxWidth: gtx.Constraints.Max.X, MinWidth: gtx.Constraints.Min.X, Locale: gtx.Locale,
	}, s)
	var rects []image.Rectangle
	at, next := 0, 0 // the rune a cluster of glyphs starts at; the mark that is looked for
	var left, right fixed.Int26_6
	inCluster := false
	for g, ok := t.Shaper.NextGlyph(); ok && next < len(marks); g, ok = t.Shaper.NextGlyph() {
		if g.Flags&text.FlagTruncator != 0 {
			break
		}
		if !inCluster {
			left, right, inCluster = g.X, g.X+g.Advance, true
		}
		left, right = min(left, g.X), max(right, g.X+g.Advance)
		if g.Flags&text.FlagClusterBreak == 0 {
			continue
		}
		inCluster = false
		from, to := at, at+int(g.Runes)
		at = to
		for next < len(marks) && marks[next].To <= from {
			next++
		}
		if next == len(marks) || marks[next].From >= to {
			continue
		}
		r := image.Rect(left.Floor(), int(g.Y)-g.Ascent.Ceil(), right.Ceil(), int(g.Y)+g.Descent.Ceil())
		if n := len(rects) - 1; n >= 0 && rects[n].Min.Y == r.Min.Y && rects[n].Max.X >= r.Min.X && rects[n].Min.X <= r.Max.X {
			rects[n] = rects[n].Union(r) // the next letters of the same stretch
		} else {
			rects = append(rects, r)
		}
	}
	return rects
}

// rule draws a hairline across.
func (t *Theme) rule(gtx C) D {
	size := image.Pt(gtx.Constraints.Max.X, max(1, gtx.Dp(1)))
	fill(gtx, t.Pal.Line, image.Rectangle{Max: size})
	return D{Size: size}
}
