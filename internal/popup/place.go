package popup

import "image"

// The panel, with the preview or the details, has a window of its own beside
// the popup's. It is as large as what it shows, up to a largest size: most
// of the screen, until someone makes the window another size by hand; from
// then on that size.
//
// Its place is beside the popup, their upper edges in line: on the right if
// it has room there, otherwise on the left, and over the popup only if
// neither side has room. On the side it first came up on, it stays while
// the popup is up, whatever it shows next: what has no room there any more
// reaches over the popup, and does not go to the other side. Once someone
// has moved it, it keeps the place it was given, counted from the popup's
// corner: it opens there wherever the popup comes up.

// Side is the side of the popup the panel is on.
type Side int

const (
	AnySide Side = iota // not on one yet: the one that has room
	RightSide
	LeftSide
)

// Place is what is remembered of the panel's window between its uses.
// Offset and Size are counted in the units of a screen without scaling, 96
// to the inch, so that they are the same beside a popup on a screen with
// another scaling; everything else here is in the pixels of the screen the
// popup is on, which has dpi of them to the inch.
type Place struct {
	Moved  bool        // it was moved by hand, and Offset counts
	Offset image.Point // its upper left corner, counted from the popup's
	Size   image.Point // as large as it was made by hand: the largest it gets; zero if it never was
}

// pixels is a point in units, in the pixels of a screen; units is the way
// back.
func pixels(p image.Point, dpi int) image.Point {
	return image.Pt(scale(p.X, dpi, 96), scale(p.Y, dpi, 96))
}

func units(p image.Point, dpi int) image.Point {
	return image.Pt(scale(p.X, 96, dpi), scale(p.Y, 96, dpi))
}

// scale is v times a by b, rounded to the nearest.
func scale(v, a, b int) int {
	if v < 0 {
		return -scale(-v, a, b)
	}
	return (v*a + b/2) / b
}

// Most is the largest the panel's window gets on a screen that leaves
// work to programs: 88 % of that, or as large as it was made by hand.
func (p Place) Most(work image.Rectangle, dpi int) image.Point {
	if size := pixels(p.Size, dpi); size.X > 0 && size.Y > 0 {
		return image.Pt(min(size.X, work.Dx()), min(size.Y, work.Dy()))
	}
	return image.Pt(work.Dx()*88/100, work.Dy()*88/100)
}

// Beside is where the panel's window goes for a popup that is at list, on
// a screen that leaves work to programs: as large as its content wants, no
// larger than Most, with a small gap between the two windows; and the side
// it is on then. on is the side it is on already, which it keeps. A panel
// that was moved by hand is on no side, and may come to lie outside that
// screen; Inward brings it into the screen it is on then.
func (p Place) Beside(list, work image.Rectangle, want image.Point, dpi int, on Side) (image.Rectangle, Side) {
	gap := scale(8, dpi, 96)
	most := p.Most(work, dpi)
	size := image.Pt(min(want.X, most.X), min(want.Y, most.Y))
	right, left := list.Max.X+gap, list.Min.X-gap-size.X
	if p.Moved {
		at := list.Min.Add(pixels(p.Offset, dpi))
		return image.Rectangle{Min: at, Max: at.Add(size)}, AnySide
	}
	if on == AnySide {
		on = RightSide
		if right+size.X > work.Max.X && left >= work.Min.X {
			on = LeftSide
		}
	}
	at := image.Pt(right, list.Min.Y)
	if on == LeftSide {
		at.X = left
	}
	return Inward(image.Rectangle{Min: at, Max: at.Add(size)}, work), on
}

// Inward moves a window as far as it takes for all of it to be in what a
// screen leaves to programs, and makes it no larger than that.
func Inward(r, work image.Rectangle) image.Rectangle {
	size := image.Pt(min(r.Dx(), work.Dx()), min(r.Dy(), work.Dy()))
	at := image.Pt(max(work.Min.X, min(r.Min.X, work.Max.X-size.X)), max(work.Min.Y, min(r.Min.Y, work.Max.Y-size.Y)))
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

// Left is what to remember when the panel's window is found somewhere
// else than where it was put, beside a popup at list: someone has moved it,
// or made it another size, or both.
func (p Place) Left(list, placed, found image.Rectangle, dpi int) Place {
	if found.Min != placed.Min {
		p.Moved, p.Offset = true, units(found.Min.Sub(list.Min), dpi)
	}
	if found.Size() != placed.Size() {
		p.Size = units(found.Size(), dpi)
	}
	return p
}
