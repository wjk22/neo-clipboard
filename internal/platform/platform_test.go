package platform

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

// bitmap builds a CF_DIB: 2×2 pixels, red and green on top, blue and white below.
func bitmap(bits int, topDown, bitfields bool, alpha byte) []byte {
	le := binary.LittleEndian
	header := make([]byte, 40)
	le.PutUint32(header[0:], 40)
	le.PutUint32(header[4:], 2)
	height := int32(2)
	if topDown {
		height = -2
	}
	le.PutUint32(header[8:], uint32(height))
	le.PutUint16(header[12:], 1)
	le.PutUint16(header[14:], uint16(bits))
	out := header
	if bitfields {
		le.PutUint32(header[16:], 3)
		out = le.AppendUint32(out, 0x000000FF) // red in the low byte: RGB order
		out = le.AppendUint32(out, 0x0000FF00)
		out = le.AppendUint32(out, 0x00FF0000)
	}
	rows := [][][3]byte{{{255, 0, 0}, {0, 255, 0}}, {{0, 0, 255}, {255, 255, 255}}} // r, g, b
	if !topDown {
		rows[0], rows[1] = rows[1], rows[0]
	}
	for _, row := range rows {
		for _, p := range row {
			if bitfields {
				out = append(out, p[0], p[1], p[2], 0)
			} else {
				out = append(out, p[2], p[1], p[0])
				if bits == 32 {
					out = append(out, alpha)
				}
			}
		}
		if bits == 24 {
			out = append(out, 0, 0) // rows are padded to four bytes
		}
	}
	return out
}

func TestDIBToPNG(t *testing.T) {
	want := [4][4]uint8{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 255, 255}}
	for name, dib := range map[string][]byte{
		"24 bit bottom-up":           bitmap(24, false, false, 0),
		"24 bit top-down":            bitmap(24, true, false, 0),
		"32 bit, fourth byte unused": bitmap(32, false, false, 0),
		"32 bit, fourth byte opaque": bitmap(32, false, false, 255),
		"32 bit top-down":            bitmap(32, true, false, 0),
		"32 bit with colour masks":   bitmap(32, false, true, 0),
	} {
		file, w, h, err := dibToPNG(dib)
		if err != nil || w != 2 || h != 2 {
			t.Errorf("%s: %d×%d, %v", name, w, h, err)
			continue
		}
		if pw, ph, err := pngSize(file); err != nil || pw != 2 || ph != 2 {
			t.Errorf("%s: PNG size %d×%d, %v", name, pw, ph, err)
		}
		img, err := png.Decode(bytes.NewReader(file))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for i, p := range want {
			r, g, b, a := img.At(i%2, i/2).RGBA()
			if got := [4]uint8{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), uint8(a >> 8)}; got != p {
				t.Errorf("%s: pixel %d is %v, want %v", name, i, got, p)
			}
		}
	}
	// Half-transparent pixels keep their transparency.
	file, _, _, err := dibToPNG(bitmap(32, false, false, 128))
	if err != nil {
		t.Fatal(err)
	}
	img, _ := png.Decode(bytes.NewReader(file))
	if _, _, _, a := img.At(0, 0).RGBA(); a>>8 != 128 {
		t.Errorf("alpha 128 came out as %d", a>>8)
	}
	for name, dib := range map[string][]byte{
		"empty":      nil,
		"8 bit":      bitmap(8, false, false, 0),
		"cut short":  bitmap(32, false, false, 0)[:44],
		"zero width": append(append([]byte{40, 0, 0, 0}, 0, 0, 0, 0), make([]byte, 40)...),
	} {
		if _, _, _, err := dibToPNG(dib); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDecodeUnicode(t *testing.T) {
	for name, c := range map[string]struct {
		in   []byte
		want string
	}{
		"UTF-8":           {[]byte("Müller €"), "Müller €"},
		"UTF-8 with mark": {append([]byte{0xEF, 0xBB, 0xBF}, "Müller"...), "Müller"},
		"UTF-16 LE":       {[]byte{0xFF, 0xFE, 'M', 0, 0xFC, 0, 'l', 0}, "Mül"},
		"UTF-16 BE":       {[]byte{0xFE, 0xFF, 0, 'M', 0, 0xFC}, "Mü"},
		"empty":           {nil, ""},
	} {
		if got, ok := decodeUnicode(c.in); !ok || got != c.want {
			t.Errorf("%s: %q, %v", name, got, ok)
		}
	}
	if _, ok := decodeUnicode([]byte{'M', 0x81, 'l'}); ok { // "Mül" in code page 850
		t.Error("code page bytes passed as Unicode")
	}
	if got := DecodeInput([]byte("plain")); got != "plain" {
		t.Errorf("DecodeInput: %q", got)
	}
}

func TestAppName(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Program Files\Mozilla Firefox\firefox.exe`: "firefox",
		`C:\Windows\EXPLORER.EXE`:                      "explorer",
		`C:\Tools\Some App.exe`:                        "some-app",
		`/usr/bin/foot`:                                "foot",
		``:                                             "",
	} {
		if got := appName(in); got != want {
			t.Errorf("appName(%q) = %q, want %q", in, got, want)
		}
	}
}
