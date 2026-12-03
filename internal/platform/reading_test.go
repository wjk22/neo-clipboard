package platform

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func pngOf(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReadable(t *testing.T) {
	// A small picture is made twice as large; its colours come out in the
	// order blue, green, red, and what is see-through is white.
	small := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for x := 0; x < 4; x++ {
		small.SetNRGBA(x, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	}
	pix, w, h, err := readable(pngOf(t, small), 10000)
	if err != nil || w != 8 || h != 4 || len(pix) != 8*4*4 {
		t.Fatalf("small: %d×%d, %d bytes, %v", w, h, len(pix), err)
	}
	if got := pix[:4]; got[0] != 50 || got[1] != 100 || got[2] != 200 || got[3] != 255 {
		t.Errorf("the first pixel is %v, not blue 50, green 100, red 200", got)
	}
	if got := pix[len(pix)-4:]; got[0] != 255 || got[1] != 255 || got[2] != 255 || got[3] != 255 {
		t.Errorf("the see-through corner is %v, not white", got)
	}

	// A large one stays as it is, and one beyond what the recognition takes
	// is made to fit.
	large := image.NewGray(image.Rect(0, 0, 2400, 30))
	if _, w, h, err := readable(pngOf(t, large), 10000); err != nil || w != 2400 || h != 30 {
		t.Errorf("large: %d×%d %v", w, h, err)
	}
	if _, w, h, err := readable(pngOf(t, large), 1200); err != nil || w != 1200 || h != 15 {
		t.Errorf("too large: %d×%d %v", w, h, err)
	}
	if _, w, h, err := readable(pngOf(t, small), 6); err != nil || w != 6 || h != 3 {
		t.Errorf("small, with little room: %d×%d %v", w, h, err)
	}
	if _, _, _, err := readable([]byte("no picture"), 10000); err == nil {
		t.Error("what is no picture was taken for one")
	}
}

func TestChooseReading(t *testing.T) {
	for _, c := range []struct {
		want     string
		readings []string
	}{
		{"", nil},
		{"Invoice", []string{"Invoice"}},
		{"Invoice", []string{"Invoice", "Invoice"}},
		{"Invoice", []string{"Invoice", "lnvoice"}},                      // the same letters: the user's first language
		{"Größe für Jörg", []string{"GröBe fur Jorg", "Größe für Jörg"}}, // the one that knows the letters
		{"Größe für Jörg", []string{"Größe für Jörg", "GroBe fur Jorg"}},
		{"Größe", []string{"", "Größe"}},
		{"Size", []string{"", "Size"}},
		{"Size", []string{"Size", "Размер"}}, // letters of another script don't count
	} {
		if got := choose(c.readings); got != c.want {
			t.Errorf("choose(%q) = %q, want %q", c.readings, got, c.want)
		}
	}
}
