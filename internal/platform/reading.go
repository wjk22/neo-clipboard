package platform

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"unicode"

	"golang.org/x/image/draw"
)

// ErrNoReader: Windows can read text in pictures, but has that for none of
// the languages on this computer.
var ErrNoReader = errors.New("Windows has no text recognition for any language installed here; a language added in Settings, Time & language, brings it, and the pictures are read then")

// A picture of at most this many pixels along each side is made twice as
// large before it is read: letters as small as a screen at 100 % shows them
// are read badly.
const smallPicture = 2000

// readable makes a picture ready to be read: on white, twice as large if it
// is small, no more than most pixels along a side, and as bytes in the order
// blue, green, red, alpha, row by row.
func readable(file []byte, most int) (pix []byte, width, height int, err error) {
	img, err := png.Decode(bytes.NewReader(file))
	if err != nil {
		return nil, 0, 0, err
	}
	from := img.Bounds()
	scale := 1.0
	if from.Dx() <= smallPicture && from.Dy() <= smallPicture {
		scale = 2
	}
	if longest := float64(max(from.Dx(), from.Dy())) * scale; most > 0 && longest > float64(most) {
		scale *= float64(most) / longest
	}
	width, height = max(1, int(float64(from.Dx())*scale)), max(1, int(float64(from.Dy())*scale))
	out := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
	if scale == 1 {
		draw.Draw(out, out.Bounds(), img, from.Min, draw.Over)
	} else {
		draw.BiLinear.Scale(out, out.Bounds(), img, from, draw.Over, nil)
	}
	for i := 0; i < len(out.Pix); i += 4 {
		out.Pix[i], out.Pix[i+2] = out.Pix[i+2], out.Pix[i]
	}
	return out.Pix, width, height, nil
}

// choose picks one of the readings of a picture. Each was made for one of
// the computer's languages, the first for the language the user has first.
// The first it is, unless another has more letters with a mark on them (ä,
// é, ß): a recognition that does not know such letters reads an a for an ä,
// and one that knows them finds them only where they are.
func choose(readings []string) string {
	best, most := "", -1
	for _, r := range readings {
		n := 0
		for _, c := range r {
			if c > unicode.MaxASCII && unicode.Is(unicode.Latin, c) {
				n++
			}
		}
		if n > most || best == "" {
			best, most = r, max(n, most)
		}
	}
	return best
}
