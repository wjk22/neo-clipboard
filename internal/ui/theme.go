// Package ui draws the popup with Gio and hands its keys to the model in
// internal/popup. It knows no window: the program around it gives it frames
// to draw into, so it runs, and is tested, on any system.
package ui

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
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
}

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

// The two palettes; Windows' dark or light setting picks one.
var (
	Dark = Palette{
		Back: rgb(0x1f2023), Text: rgb(0xe8e8e8), Muted: rgb(0x9da3ab), Faint: rgb(0x6c7178),
		Selected: rgb(0x2d4a73), Line: rgb(0x34373c), Accent: rgb(0x6cb0ff), Attention: rgb(0xe5a84b),
	}
	Light = Palette{
		Back: rgb(0xffffff), Text: rgb(0x1c1c1c), Muted: rgb(0x5d636b), Faint: rgb(0x9aa0a8),
		Selected: rgb(0xd4e5fc), Line: rgb(0xe2e4e8), Accent: rgb(0x1764c8), Attention: rgb(0xa35a00),
	}
)

// Theme is how the popup looks.
type Theme struct {
	Shaper *text.Shaper
	Pal    Palette
	Dark   bool
}

// The typefaces: Windows' own first, Go's as what is always there.
const (
	face = font.Typeface("Segoe UI, Go")
	mono = font.Typeface("Cascadia Mono, Consolas, Go Mono")
)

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
	l := widget.Label{MaxLines: lines, Truncator: "…"}
	return l.Layout(gtx, t.Shaper, font.Font{Typeface: tf}, size, s, ink(gtx, c))
}

// rule draws a hairline across.
func (t *Theme) rule(gtx C) D {
	size := image.Pt(gtx.Constraints.Max.X, max(1, gtx.Dp(1)))
	fill(gtx, t.Pal.Line, image.Rectangle{Max: size})
	return D{Size: size}
}
