package platform

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"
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

func TestPNGToDIBAndBack(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.SetNRGBA(0, 0, color.NRGBA{255, 0, 0, 255})
	img.SetNRGBA(2, 0, color.NRGBA{0, 255, 0, 255})
	img.SetNRGBA(0, 1, color.NRGBA{0, 0, 255, 255})
	img.SetNRGBA(1, 1, color.NRGBA{0, 0, 0, 0}) // see-through: white in a bitmap
	img.SetNRGBA(2, 1, color.NRGBA{10, 20, 30, 255})
	var file bytes.Buffer
	if err := png.Encode(&file, img); err != nil {
		t.Fatal(err)
	}
	dib, err := pngToDIB(file.Bytes())
	if err != nil || len(dib) != 40+4*3*2 {
		t.Fatalf("%d bytes, %v", len(dib), err)
	}
	back, w, h, err := dibToPNG(dib)
	if err != nil || w != 3 || h != 2 {
		t.Fatalf("back: %dx%d, %v", w, h, err)
	}
	got, err := png.Decode(bytes.NewReader(back))
	if err != nil {
		t.Fatal(err)
	}
	for at, want := range map[image.Point]color.NRGBA{
		{0, 0}: {255, 0, 0, 255}, {2, 0}: {0, 255, 0, 255}, {0, 1}: {0, 0, 255, 255},
		{1, 1}: {255, 255, 255, 255}, {2, 1}: {10, 20, 30, 255},
	} {
		if c := color.NRGBAModel.Convert(got.At(at.X, at.Y)); c != want {
			t.Errorf("pixel %v: %v, want %v", at, c, want)
		}
	}
	if _, err := pngToDIB([]byte("not a picture")); err == nil {
		t.Error("no error for what is no PNG")
	}
}

func TestParseHotkey(t *testing.T) {
	for in, want := range map[string]Hotkey{
		"Ctrl+`":         {Ctrl: true, Key: "`"},
		"ctrl + alt + v": {Ctrl: true, Alt: true, Key: "V"},
		"Win+Shift+C":    {Win: true, Shift: true, Key: "C"},
		"Ctrl+F12":       {Ctrl: true, Key: "F12"},
		"F9":             {Key: "F9"},
		"Alt+Space":      {Alt: true, Key: "SPACE"},
		"Control+1":      {Ctrl: true, Key: "1"},
	} {
		if got, err := ParseHotkey(in); err != nil || got != want {
			t.Errorf("%q: %+v, %v", in, got, err)
		}
	}
	// However it was typed, it is written one way, which reads as the same.
	for in, want := range map[string]string{"ctrl + alt + v": "Ctrl+Alt+V", "control+`": "Ctrl+`", "shift+WIN+c": "Shift+Win+C", "alt+space": "Alt+Space", "f9": "F9", "ctrl+alt+f12": "Ctrl+Alt+F12"} {
		h, _ := ParseHotkey(in)
		if again, err := ParseHotkey(h.String()); h.String() != want || err != nil || again != h {
			t.Errorf("%q is written %q, which reads as %+v, %v", in, h.String(), again, err)
		}
	}
	// What is no hotkey leaves nothing that could be taken for one: a key
	// alone would be taken from every program's typing.
	for _, in := range []string{"", "V", "Shift+V", "Space", "`", "F", "Ctrl+F25", "Ctrl+F0", "Ctrl+", "Ctrl+Enter", "Hyper+V", "Ctrl+V+Alt", "Ctrl+ab"} {
		if got, err := ParseHotkey(in); err == nil || got != (Hotkey{}) {
			t.Errorf("%q is taken for a hotkey: %+v, %v", in, got, err)
		}
	}
}

// desk is a desktop for pasting: a window in front, a clipboard that counts
// its changes, keys that may be held, and what was typed into which window.
type pasteDesk struct {
	front    uintptr
	sequence uint32
	mark     Mark // of the write that is on the clipboard; the zero one for another program's copy
	busy     bool // another program holds the clipboard
	held     int  // for so many looks a key is still down
	typed    []uintptr
	waits    int
	during   func(waits int) // what happens while paste waits
	reading  func()          // what happens while paste reads the mark
}

func (d *pasteDesk) typing() typing {
	return typing{
		held: func() string {
			if d.held--; d.held >= 0 {
				return "Shift"
			}
			return ""
		},
		front:    func() uintptr { return d.front },
		sequence: func() uint32 { return d.sequence },
		mine: func(m Mark) error {
			if d.reading != nil {
				defer d.reading()
			}
			switch {
			case d.busy:
				return errors.New("held by another program")
			case d.mark == (Mark{}) || d.mark != m:
				return errChanged
			}
			return nil
		},
		send: func() error { d.typed = append(d.typed, d.front); return nil },
		wait: func(time.Duration) {
			d.waits++
			if d.during != nil {
				d.during(d.waits)
			}
		},
	}
}

func TestPasteTypesIntoTheTargetOnly(t *testing.T) {
	const target, other = 100, 200
	ours, theirs := Mark{1}, Mark{2}
	// All as it should be: the target gets the keys.
	d := &pasteDesk{front: target, sequence: 7, mark: ours}
	if held, err := d.typing().paste(target, 7, ours); err != nil || held != "" || len(d.typed) != 1 || d.typed[0] != target {
		t.Errorf("the plain case: %q, %v, typed into %v", held, err, d.typed)
	}
	// The keys of the hotkey are still down for a moment: it waits.
	d = &pasteDesk{front: target, sequence: 7, mark: ours, held: 5}
	if held, err := d.typing().paste(target, 7, ours); err != nil || held != "" || len(d.typed) != 1 || d.waits != 6 {
		t.Errorf("keys held for a moment: %q, %v, typed into %v after %d waits", held, err, d.typed, d.waits)
	}
	// Shift is held on, as after Shift+Enter while the person waits for the
	// paste: it is let go, and the paste is typed. So is a key pressed during
	// the last wait, or while the mark is read.
	for name, d := range map[string]*pasteDesk{
		"held on":               {front: target, sequence: 7, mark: ours, held: 1000},
		"pressed meanwhile":     {front: target, sequence: 7, mark: ours},
		"pressed while reading": {front: target, sequence: 7, mark: ours},
	} {
		switch name {
		case "pressed meanwhile":
			d.during = func(int) { d.held = 1 }
		case "pressed while reading":
			d.reading = func() { d.held = 1 }
		}
		if held, err := d.typing().paste(target, 7, ours); err != nil || held != "Shift" || len(d.typed) != 1 || d.typed[0] != target {
			t.Errorf("Shift %s: %q, %v, typed into %v", name, held, err, d.typed)
		}
		if name == "held on" && d.waits != 71 {
			t.Errorf("Shift held on: %d waits", d.waits)
		}
	}
	for name, d := range map[string]*pasteDesk{
		// Another window comes to the front after the target was brought
		// there, while paste waits for the target to take the keyboard.
		"another window in front": {front: target, sequence: 7, mark: ours, during: nil},
		"the popup again":         {front: other, sequence: 7, mark: ours},
		"the clipboard changed":   {front: target, sequence: 8, mark: ours},
		"another program's copy":  {front: target, sequence: 7},
		// Another nclip wrote after this one, before the sequence number was
		// read: the number is that write's, and so is the mark.
		"another nclip's write": {front: target, sequence: 7, mark: theirs},
		// The mark can't be read: another program keeps the clipboard open.
		"the clipboard is held by another program": {front: target, sequence: 7, mark: ours, busy: true},
	} {
		if name == "another window in front" {
			d.during = func(int) { d.front = other }
		}
		if _, err := d.typing().paste(target, 7, ours); err == nil || len(d.typed) != 0 {
			t.Errorf("%s: %v, typed into %v", name, err, d.typed)
		}
	}
	// Reading the mark can take a moment, while another program has the
	// clipboard open. What changes in that moment is seen: the mark was this
	// write's, and still nothing is typed.
	for name, change := range map[string]func(d *pasteDesk){
		"another window came to the front": func(d *pasteDesk) { d.front = other },
		"something else was copied":        func(d *pasteDesk) { d.sequence++ },
	} {
		d := &pasteDesk{front: target, sequence: 7, mark: ours}
		d.reading = func() { change(d) }
		if _, err := d.typing().paste(target, 7, ours); err == nil || len(d.typed) != 0 {
			t.Errorf("while the mark was read, %s: %v, typed into %v", name, err, d.typed)
		}
	}
}

func TestDropFiles(t *testing.T) {
	b := dropFiles([]string{`C:\a.txt`, `D:\ü`})
	if len(b) != 20+2*(8+1)+2*(4+1)+2 || b[0] != 20 || b[16] != 1 {
		t.Errorf("%d bytes: %v", len(b), b)
	}
	if b[len(b)-1]|b[len(b)-2]|b[len(b)-3]|b[len(b)-4] != 0 {
		t.Error("the list does not end with two zeros")
	}
}

func TestTrayIcon(t *testing.T) {
	for _, size := range []int{16, 20, 24, 32, 48} {
		on, paused := trayIcon(size, false), trayIcon(size, true)
		if on.Bounds().Dx() != size || on.Bounds().Dy() != size {
			t.Fatalf("size %d: %v", size, on.Bounds())
		}
		// Clear in the corners, solid in the middle, and the two differ.
		if on.NRGBAAt(0, 0).A != 0 || on.NRGBAAt(size/2, size/4+1).A != 255 {
			t.Errorf("size %d: corner %v, middle %v", size, on.NRGBAAt(0, 0), on.NRGBAAt(size/2, size/4+1))
		}
		if bytes.Equal(on.Pix, paused.Pix) {
			t.Errorf("size %d: paused looks like recording", size)
		}
	}
}

// A copy goes onto the clipboard whole or not at all.
// The popup has its corner at the mouse pointer, and is all on the screen.
func TestInward(t *testing.T) {
	work := image.Rect(-1920, 0, 0, 1040) // a screen left of the main one, with a taskbar
	size := image.Pt(960, 678)
	for _, c := range []struct {
		name string
		at   image.Point
		want image.Point
	}{
		{"room on all sides", image.Pt(-1800, 100), image.Pt(-1800, 100)},
		{"too far right", image.Pt(-300, 100), image.Pt(-960, 100)},
		{"too far down", image.Pt(-1800, 900), image.Pt(-1800, 362)},
		{"in the lower right corner", image.Pt(-1, 1039), image.Pt(-960, 362)},
		{"on the taskbar, below the work area", image.Pt(-1000, 1070), image.Pt(-1000, 362)},
		{"left of the screen", image.Pt(-2000, -5), image.Pt(-1920, 0)},
	} {
		got := inward(c.at, size, work)
		if got.Min != c.want || got.Size() != size {
			t.Errorf("%s: at %v the popup is %v, want its corner at %v", c.name, c.at, got, c.want)
		}
	}
}

func TestPublish(t *testing.T) {
	forms := []form{{1, []byte("own")}, {2, []byte("private")}, {3, []byte("the words")}}
	var set []uintptr
	emptied := 0
	if err := publish(forms, func(f form) error { set = append(set, f.format); return nil }, func() { emptied++ }); err != nil || len(set) != 3 || emptied != 0 {
		t.Errorf("all three taken: %v, set %v, emptied %d times", err, set, emptied)
	}
	// The clipboard refuses the second form: what is there already goes,
	// and the content never gets there.
	set = nil
	refused := errors.New("refused")
	err := publish(forms, func(f form) error {
		if f.format == 2 {
			return refused
		}
		set = append(set, f.format)
		return nil
	}, func() { emptied++ })
	if err != refused || len(set) != 1 || set[0] != 1 || emptied != 1 {
		t.Errorf("the second refused: %v, set %v, emptied %d times", err, set, emptied)
	}
}

// A text form of the clipboard ends at its zero; what the memory holds
// behind it is not part of it.
func TestUpToZero(t *testing.T) {
	for in, want := range map[string]string{"<b>x</b>\x00": "<b>x</b>", "{\\rtf1}\x00\x00garbage": `{\rtf1}`, "no end": "no end", "": "", "\x00": ""} {
		if got := string(upToZero([]byte(in))); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if RichLimit(1<<20) != 8<<20 {
		t.Errorf("the limit for a form of a 1 MB text: %d", RichLimit(1<<20))
	}
}

func TestScaling(t *testing.T) {
	for dpi, want := range map[int]int{0: 96, 96: 96, 120: 120, 144: 120, 168: 120, 192: 120} {
		if got := scaling(dpi); got != want {
			t.Errorf("scaling(%d) = %d, want %d", dpi, got, want)
		}
	}
}

// macDesk is a Mac for the paste rule to ask.
type macDesk struct {
	trusted  bool
	front    int
	sequence uint32
	mark     Mark
	held     int    // how many more times a key is seen held down
	back     int    // how many more looks the target takes to come back to the front, from somewhere else
	reading  func() // called while the mark is read
	asked    int    // how often it was asked whether nclip may type
	looked   int    // how often it was asked which program is in front
	typed    []int  // the programs that got Cmd+V
	waited   time.Duration
}

func (d *macDesk) typing(target int) macTyping {
	return macTyping{
		trusted: func() bool { d.asked++; return d.trusted },
		held: func() bool {
			if d.held > 0 {
				d.held--
				return true
			}
			return false
		},
		front: func() int {
			d.looked++
			if d.back > 0 {
				d.back--
				return target + 1
			}
			return d.front
		},
		sequence: func() uint32 { return d.sequence },
		mine: func(mark Mark) error {
			if d.reading != nil {
				d.reading()
			}
			if mark != d.mark {
				return errChanged
			}
			return nil
		},
		send:    func() { d.typed = append(d.typed, d.front) },
		wait:    func(t time.Duration) { d.waited += t },
		refused: errors.New("refused"),
	}
}

func TestPasteOnAMac(t *testing.T) {
	const target, other = 100, 200
	ours, theirs := Mark{1}, Mark{2}
	desk := func() *macDesk { return &macDesk{trusted: true, front: target, sequence: 7, mark: ours} }

	// All as it should be: the target gets the keys, once.
	d := desk()
	if err := d.typing(target).paste(target, 7, ours); err != nil || len(d.typed) != 1 || d.typed[0] != target {
		t.Errorf("the plain case: %v, typed into %v", err, d.typed)
	}
	// The target takes a moment to come back to the front when the popup
	// has gone, and the keys of the popup's shortcut are still down.
	d = desk()
	d.back, d.held = 20, 5
	if err := d.typing(target).paste(target, 7, ours); err != nil || len(d.typed) != 1 {
		t.Errorf("the target comes back, the keys are let go: %v, typed into %v", err, d.typed)
	}
	// Called from no program: nothing is typed, and macOS is not even asked
	// whether nclip may type.
	d = desk()
	if err := d.typing(target).paste(0, 7, ours); !errors.Is(err, errNoTarget) || len(d.typed) != 0 || d.asked != 0 || d.looked != 0 {
		t.Errorf("no target: %v, typed into %v, asked %d times", err, d.typed, d.asked)
	}
	// macOS does not let nclip type: that is said before anything is waited for.
	d = desk()
	d.trusted = false
	if err := d.typing(target).paste(target, 7, ours); err == nil || err.Error() != "refused" || len(d.typed) != 0 || d.waited != 0 {
		t.Errorf("not let to type: %v, typed into %v, waited %v", err, d.typed, d.waited)
	}
	for name, change := range map[string]func(d *macDesk){
		"another program stays in front": func(d *macDesk) { d.front = other },
		"keys held on":                   func(d *macDesk) { d.held = 1000 },
		"the clipboard changed":          func(d *macDesk) { d.sequence = 8 },
		"another program's copy":         func(d *macDesk) { d.mark = Mark{} },
		"another nclip's write":          func(d *macDesk) { d.mark = theirs },
	} {
		d := desk()
		change(d)
		if err := d.typing(target).paste(target, 7, ours); err == nil || len(d.typed) != 0 {
			t.Errorf("%s: %v, typed into %v", name, err, d.typed)
		}
	}
	// What changes while the mark is read is seen: the mark was this
	// write's, and still nothing is typed.
	for name, change := range map[string]func(d *macDesk){
		"another program came to the front": func(d *macDesk) { d.front = other },
		"a key was pressed":                 func(d *macDesk) { d.held = 1 },
		"something else was copied":         func(d *macDesk) { d.sequence++ },
		"the leave to type was taken back":  func(d *macDesk) { d.trusted = false },
	} {
		d := desk()
		d.reading = func() { change(d) }
		if err := d.typing(target).paste(target, 7, ours); err == nil || len(d.typed) != 0 {
			t.Errorf("while the mark was read, %s: %v, typed into %v", name, err, d.typed)
		}
	}
}
