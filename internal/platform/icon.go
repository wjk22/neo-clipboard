package platform

import (
	"image"
	"image/color"
)

// trayIcon draws nclip's icon for the tray at a size in pixels: a clipboard
// with lines of writing; while recording is paused, a grey one with the two
// bars of a pause sign. It is drawn rather than stored so that it is sharp
// at every size a screen asks for.
func trayIcon(size int, paused bool) *image.NRGBA {
	board, clasp := color.NRGBA{0x2f, 0x7d, 0xe1, 255}, color.NRGBA{0x16, 0x4e, 0x9c, 255}
	if paused {
		board, clasp = color.NRGBA{0x8b, 0x90, 0x99, 255}, color.NRGBA{0x55, 0x5a, 0x63, 255}
	}
	white := color.NRGBA{255, 255, 255, 255}
	type shape struct {
		x0, y0, x1, y1, round float64
		c                     color.NRGBA
	}
	shapes := []shape{
		{0.12, 0.12, 0.88, 0.98, 0.13, board},
		{0.31, 0.02, 0.69, 0.25, 0.07, clasp},
	}
	if paused {
		shapes = append(shapes, shape{0.31, 0.42, 0.44, 0.84, 0.03, white}, shape{0.56, 0.42, 0.69, 0.84, 0.03, white})
	} else {
		shapes = append(shapes, shape{0.27, 0.40, 0.73, 0.50, 0.03, white}, shape{0.27, 0.58, 0.73, 0.68, 0.03, white}, shape{0.27, 0.76, 0.57, 0.86, 0.03, white})
	}
	inside := func(s shape, x, y float64) bool {
		if x < s.x0 || x > s.x1 || y < s.y0 || y > s.y1 {
			return false
		}
		// In a corner, inside means inside the corner's circle.
		cx, cy := min(max(x, s.x0+s.round), s.x1-s.round), min(max(y, s.y0+s.round), s.y1-s.round)
		return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= s.round*s.round
	}
	// Every pixel is the average of a grid of points in it, for smooth edges.
	const grid = 4
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var r, g, b, a int
			for sy := 0; sy < grid; sy++ {
				for sx := 0; sx < grid; sx++ {
					x := (float64(px) + (float64(sx)+0.5)/grid) / float64(size)
					y := (float64(py) + (float64(sy)+0.5)/grid) / float64(size)
					for i := len(shapes) - 1; i >= 0; i-- {
						if inside(shapes[i], x, y) {
							c := shapes[i].c
							r, g, b, a = r+int(c.R), g+int(c.G), b+int(c.B), a+1
							break
						}
					}
				}
			}
			if a > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(255 * a / (grid * grid))})
			}
		}
	}
	return img
}
