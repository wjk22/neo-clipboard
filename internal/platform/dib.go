package platform

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
)

// dibToPNG turns a clipboard bitmap (CF_DIB: a BITMAPINFOHEADER and its
// pixels) into a PNG file. It reads the two formats screenshots and picture
// programs put on the clipboard, 24 and 32 bits per pixel, uncompressed.
func dibToPNG(dib []byte) (out []byte, width, height int, err error) {
	bad := errors.New("a bitmap format nclip doesn't read")
	if len(dib) < 40 {
		return nil, 0, 0, bad
	}
	le := binary.LittleEndian
	header := int(le.Uint32(dib[0:]))
	w := int(int32(le.Uint32(dib[4:])))
	h := int(int32(le.Uint32(dib[8:])))
	bits := int(le.Uint16(dib[14:]))
	compression := le.Uint32(dib[16:])
	topDown := h < 0
	if topDown {
		h = -h
	}
	if header < 40 || header > len(dib) || w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 {
		return nil, 0, 0, bad
	}
	// Where red, green and blue sit in a pixel: BGR order unless masks say otherwise.
	masks := [3]uint32{0x00FF0000, 0x0000FF00, 0x000000FF}
	pixels := header
	switch {
	case compression == 0 && (bits == 24 || bits == 32): // BI_RGB
	case compression == 3 && bits == 32: // BI_BITFIELDS
		at := 40 // inside a longer header, or right after the short one
		if header == 40 {
			pixels += 12
		}
		if len(dib) < at+12 {
			return nil, 0, 0, bad
		}
		for i := range masks {
			masks[i] = le.Uint32(dib[at+4*i:])
		}
	default:
		return nil, 0, 0, bad
	}
	var shift [3]uint
	for i, m := range masks {
		if m != 0xFF && m != 0xFF00 && m != 0xFF0000 && m != 0xFF000000 {
			return nil, 0, 0, bad
		}
		for m>>shift[i]&1 == 0 {
			shift[i]++
		}
	}
	bytesPer := bits / 8
	stride := (w*bytesPer + 3) &^ 3
	if len(dib) < pixels+stride*h {
		return nil, 0, 0, bad
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// The fourth byte is transparency in some programs and unused (zero) in
	// others, screenshots among them. If it is zero everywhere, the picture
	// is opaque.
	alpha := false
	for y := 0; y < h; y++ {
		row := dib[pixels+stride*y:]
		if !topDown {
			row = dib[pixels+stride*(h-1-y):]
		}
		for x := 0; x < w; x++ {
			var v uint32
			if bytesPer == 4 {
				v = le.Uint32(row[4*x:])
			} else {
				v = uint32(row[3*x]) | uint32(row[3*x+1])<<8 | uint32(row[3*x+2])<<16
			}
			a := uint8(0xFF)
			if bytesPer == 4 && compression == 0 {
				a = uint8(v >> 24)
				alpha = alpha || a != 0
			}
			img.SetNRGBA(x, y, color.NRGBA{uint8(v >> shift[0]), uint8(v >> shift[1]), uint8(v >> shift[2]), a})
		}
	}
	if !alpha {
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 0xFF
		}
	}
	var buf bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), w, h, nil
}

// pngToDIB turns a PNG file into a clipboard bitmap (CF_DIB), for the
// programs that take no PNG from the clipboard. Such a bitmap knows no
// transparency, so what is see-through in the picture becomes white.
func pngToDIB(file []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(file))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	dib := make([]byte, 40+4*w*h)
	le := binary.LittleEndian
	le.PutUint32(dib[0:], 40)
	le.PutUint32(dib[4:], uint32(w))
	le.PutUint32(dib[8:], uint32(h)) // rows from the bottom up
	le.PutUint16(dib[12:], 1)
	le.PutUint16(dib[14:], 32)
	le.PutUint32(dib[20:], uint32(4*w*h))
	for y := 0; y < h; y++ {
		row := dib[40+4*w*(h-1-y):]
		for x := 0; x < w; x++ {
			// Colours come with their transparency worked in: on white,
			// what is missing to full is white.
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			rest := 0xFFFF - a
			row[4*x], row[4*x+1], row[4*x+2], row[4*x+3] = uint8((bl+rest)>>8), uint8((g+rest)>>8), uint8((r+rest)>>8), 0xFF
		}
	}
	return dib, nil
}

// pngSize reads a PNG file's width and height.
func pngSize(file []byte) (width, height int, err error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(file))
	return cfg.Width, cfg.Height, err
}
