package popup

import "image"

// The preview's window is as large as what it shows, inside a frame: the
// place and the largest size it may have on a screen. The frame is most of
// the screen until the window is moved or resized by hand; then it is where
// and how large the window was left.

// Place is a remembered frame: the screen it is on, by Windows' name for it,
// and the frame counted from the corner of that screen's work area.
type Place struct {
	Screen string
	Frame  image.Rectangle
}

// DefaultFrame is the frame on a screen nothing is remembered for: 88 % of
// its work area, in its middle.
func DefaultFrame(work image.Rectangle) image.Rectangle {
	size := image.Pt(work.Dx()*88/100, work.Dy()*88/100)
	at := work.Min.Add(work.Size().Sub(size).Div(2))
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

// Frame is the preview's frame for a popup that is on the screen with the
// work area home, in the coordinates of the desktop. screens are the work
// areas of the screens that are there, by name. What was remembered counts
// if its screen is still there; it is never larger than that screen.
// Otherwise the frame is the default one on the popup's own screen, where
// the preview then opens in the middle.
func Frame(remembered Place, home image.Rectangle, screens map[string]image.Rectangle) (frame, work image.Rectangle) {
	work, there := screens[remembered.Screen]
	if !there || remembered.Frame.Empty() {
		return DefaultFrame(home), home
	}
	frame = remembered.Frame.Add(work.Min)
	if frame.Dx() > work.Dx() {
		frame.Max.X = frame.Min.X + work.Dx()
	}
	if frame.Dy() > work.Dy() {
		frame.Max.Y = frame.Min.Y + work.Dy()
	}
	return frame, work
}

// Fit is where the preview's window goes: as large as its content wants,
// no larger than the frame, around the middle of the frame, and inside the
// screen's work area.
func Fit(frame, work image.Rectangle, want image.Point) image.Rectangle {
	size := image.Pt(min(want.X, frame.Dx(), work.Dx()), min(want.Y, frame.Dy(), work.Dy()))
	at := frame.Min.Add(frame.Size().Sub(size).Div(2))
	at.X = max(work.Min.X, min(at.X, work.Max.X-size.X))
	at.Y = max(work.Min.Y, min(at.Y, work.Max.Y-size.Y))
	return image.Rectangle{Min: at, Max: at.Add(size)}
}

// Moved is the frame after the window was found somewhere else than where
// Fit had put it: someone moved or resized it. A window that was only moved
// takes its frame along, so that a larger content still gets the room it
// had. A window that was resized is the new frame: this is as large as the
// preview is wanted here.
func Moved(frame, placed, found image.Rectangle) image.Rectangle {
	if found.Size() == placed.Size() {
		return frame.Add(found.Min.Sub(placed.Min))
	}
	return found
}
