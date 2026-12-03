package popup

import "image"

// The panel, with the preview or the details, has a window of its own beside
// the popup's. It is as large as what it shows, up to a largest size: the
// room beside the popup, so that the popup stays in view. A picture that is
// larger is made smaller to fit there, and a text wraps.
//
// Its place is beside the popup, their upper edges in line, on the side that
// has more room, and on the right where both have as much. Where the popup
// is settles that, so the panel is on one side for as long as the popup is
// up, whatever it shows next. Only where that side is narrower than a third
// of the screen is it no room for a panel: then the panel gets most of the
// screen, and lies over the popup from the right: what it leaves in view of
// the list is how its lines begin. A panel that large, with a big picture
// in it, covers a popup that is smaller than it altogether.
//
// Once someone has moved it, it keeps the place it was given, counted from
// the popup's corner: it opens there wherever the popup comes up, and is as
// large as most of the screen at most. And once someone has made it another
// size by hand, it gets no larger than that.

// gap is what is left free between the popup and the panel, in units.
const gap = 8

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

// room is the room for the panel beside a popup at list, on a screen that
// leaves work to programs: the side that has more of it, and how wide that
// is. Less than a third of the screen is no room: the panel then goes over
// the popup, from the right.
func room(list, work image.Rectangle) (left bool, width int) {
	l, r := list.Min.X-work.Min.X, work.Max.X-list.Max.X
	switch {
	case max(l, r)*3 < work.Dx():
		return false, 0
	case l > r:
		return true, l
	}
	return false, r
}

// Most is the largest the panel's window gets for a popup that is at list,
// on a screen that leaves work to programs: the room beside the popup, all
// the way down the screen. Where that is narrower than a third of the
// screen, and for a panel that was moved by hand, it is 88 % of the screen.
// And never larger than the panel was made by hand.
func (p Place) Most(list, work image.Rectangle, dpi int) image.Point {
	most, beside := work.Size(), false
	if _, width := room(list, work); !p.Moved && width > 0 {
		most, beside = image.Pt(width-scale(gap, dpi, 96), work.Dy()), true
	}
	switch size := pixels(p.Size, dpi); {
	case size.X > 0 && size.Y > 0:
		return image.Pt(min(size.X, most.X), min(size.Y, most.Y))
	case !beside:
		return image.Pt(most.X*88/100, most.Y*88/100)
	}
	return most
}

// Beside is where the panel's window goes for a popup that is at list, on
// a screen that leaves work to programs: as large as its content wants, no
// larger than Most, with a small gap between the two windows. A panel that
// was moved by hand may come to lie outside that screen; Inward brings it
// into the screen it is on then.
func (p Place) Beside(list, work image.Rectangle, want image.Point, dpi int) image.Rectangle {
	most := p.Most(list, work, dpi)
	size := image.Pt(min(want.X, most.X), min(want.Y, most.Y))
	if p.Moved {
		at := list.Min.Add(pixels(p.Offset, dpi))
		return image.Rectangle{Min: at, Max: at.Add(size)}
	}
	gap := scale(gap, dpi, 96)
	at := image.Pt(list.Max.X+gap, list.Min.Y)
	if left, _ := room(list, work); left {
		at.X = list.Min.X - gap - size.X
	}
	return Inward(image.Rectangle{Min: at, Max: at.Add(size)}, work)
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
