//go:build shots

// shots draws the popup's views into PNG files without a window or a
// Windows computer, to look at a change before it is tried for real:
//
//	go run -tags shots ./tools/shots temp/shots
//
// It needs a graphics driver that can draw off screen (EGL on Linux). The
// fonts are Go's and the computer's, so the pictures show the layout, not
// exactly what Windows shows.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"os"
	"path/filepath"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/bip39"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
	"github.com/wjk22/neo-clipboard/internal/ui"
)

const scale = 1.5

// The list's window, and the largest the panel's may be: beside a popup
// that leaves it much room, and beside one that leaves it a narrow strip
// down the screen.
var (
	listSize    = image.Pt(1350, 840)
	panelMax    = image.Pt(1689, 908)
	panelNarrow = image.Pt(480, 1040)
)

func main() {
	out := "temp/shots"
	if len(os.Args) > 1 {
		out = os.Args[1]
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		log.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "nclip-shots")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	s, err := store.Open(dir, make([]byte, 32))
	if err != nil {
		log.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 2, 18, 21, 30, 0, time.Local)
	fill(s, now)

	m := &popup.Model{Store: s, Now: func() time.Time { return now }}
	config := app.Config{Personas: []string{"wojtek-work", "wojtek-private"}, Active: "wojtek-work", Hotkey: "Ctrl+`", Ignore: []string{"keepassxc"}}
	m.Setup = &popup.Setup{
		Config:       func() app.Config { return config },
		Save:         func(c app.Config) error { config = c; return nil },
		Autostart:    func() bool { return true },
		SetAutostart: func(bool) error { return nil },
		Words:        func() ([]string, error) { return bip39.Encode(make([]byte, 32)) },
		Show:         func(string) error { return nil },
		Pictures:     `C:\Users\wjk\AppData\Local\nclip\images`,
		File:         `C:\Users\wjk\AppData\Local\nclip\config.json`,
	}
	theme := &ui.Theme{Shaper: ui.NewShaper()}
	u := ui.New(m, theme)
	u.PanelMax = panelMax
	size := listSize
	w, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		log.Fatal("no off-screen drawing here: ", err)
	}
	defer func() { w.Release() }()
	var router input.Router
	var ops op.Ops
	frame := func() {
		ops.Reset()
		now = now.Add(16 * time.Millisecond)
		u.Layout(layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale},
			Constraints: layout.Exact(size), Source: router.Source(), Now: now})
		router.Frame(&ops)
	}
	press := func(name key.Name, mods key.Modifiers) {
		router.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
		frame()
		frame()
	}
	typ := func(text string) {
		for i, r := range text {
			router.Queue(key.EditEvent{Range: key.Range{Start: i, End: i}, Text: string(r)}, key.SelectionEvent{Start: i + 1, End: i + 1})
			frame()
		}
	}
	save := func(name string, w *headless.Window, size image.Point) {
		if err := w.Frame(&ops); err != nil {
			log.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: size})
		if err := w.Screenshot(img); err != nil {
			log.Fatal(err)
		}
		var buf bytes.Buffer
		png.Encode(&buf, img)
		file := filepath.Join(out, name+".png")
		if err := os.WriteFile(file, buf.Bytes(), 0o644); err != nil {
			log.Fatal(err)
		}
		fmt.Println(file)
	}
	var beside input.Router
	shot := func(name string) {
		time.Sleep(150 * time.Millisecond) // a picture may still be read
		frame()
		if !m.Panel() {
			save(name, w, size)
			return
		}
		// As nclipd does it: the panel has a window of its own, as large as
		// it asks for.
		preview := func(fits image.Point) {
			ops.Reset()
			u.LayoutPanel(layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: scale, PxPerSp: scale},
				Constraints: layout.Exact(fits), Source: beside.Source(), Now: now})
			beside.Frame(&ops)
		}
		preview(size)
		fits := u.PanelWant
		preview(fits)
		time.Sleep(150 * time.Millisecond)
		preview(fits)
		// One off-screen window at a time is all some drivers give.
		w.Release()
		if w, err = headless.NewWindow(fits.X, fits.Y); err != nil {
			log.Fatal(err)
		}
		save(name, w, fits)
		w.Release()
		if w, err = headless.NewWindow(size.X, size.Y); err != nil {
			log.Fatal(err)
		}
		frame()
	}

	for _, dark := range []bool{true, false} {
		look := "light"
		if dark {
			look = "dark"
		}
		theme.SetDark(dark)
		m.Columns = false
		m.Persona = ""
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		frame()
		press(key.NameDownArrow, 0)
		press(key.NameDownArrow, 0)
		shot(look + "-1-plain")
		press(key.NameTab, 0)
		shot(look + "-2-columns")
		press("P", key.ModShift) // the Go text
		shot(look + "-3-preview-code")
		press(key.NameDownArrow, 0)
		shot(look + "-4-preview-picture")
		press(key.NameDownArrow, 0)
		press(key.NameDownArrow, 0)
		shot(look + "-5-preview-writing")
		press(key.NameLeftArrow, 0)
		press(key.NameLeftArrow, 0)
		shot(look + "-6-details")
		press(key.NameEscape, 0)
		press("T", key.ModShift)
		typ("in")
		shot(look + "-7-tag-line")
		press(key.NameEscape, 0)
		press(key.NameTab, key.ModShift)
		typ("@!today rech")
		shot(look + "-8-search-persona")
		m.Persona = ""
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		typ("re")
		shot(look + "-9-found-columns")
		press(key.NameTab, 0)
		shot(look + "-10-found-plain")
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		typ("m #neo")
		press("P", key.ModShift)
		shot(look + "-11-found-preview")
		press(key.NameEscape, 0)
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		typ("pers")
		shot(look + "-12-found-secret")
		press("P", key.ModShift)
		shot(look + "-13-preview-short")
		press("V", key.ModShift)
		shot(look + "-14-preview-secret-viewed")
		press(key.NameEscape, 0)
		shot(look + "-15-secret-viewed")
		// Marks, on a list that begins with what is pinned.
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		press(key.NameDownArrow, 0)
		u.Insert()
		frame()
		press(key.NameDownArrow, 0)
		u.Insert()
		frame()
		shot(look + "-16-marks-plain")
		press(key.NameTab, 0)
		shot(look + "-17-marks-columns")
		press("T", key.ModShift)
		shot(look + "-18-marks-tag-line")
		press(key.NameEscape, 0)
		press(key.NameDeleteForward, 0)
		shot(look + "-19-thrown-away")
		typ("/trash")
		shot(look + "-20-trash")
		press("R", key.ModShift)
		press("R", key.ModShift)
		shot(look + "-21-trash-empty")
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		typ("/?")
		shot(look + "-22-help")
		press(key.NameEscape, 0)
		press("S", key.ModShift)
		shot(look + "-23-settings")
		press(key.NameDownArrow, 0)
		press(key.NameDownArrow, 0)
		press(key.NameReturn, 0)
		shot(look + "-24-settings-line")
		press(key.NameEscape, 0)
		for m.Set.Row().Is != popup.SetWords {
			press(key.NameDownArrow, 0)
		}
		press(key.NameReturn, 0)
		shot(look + "-25-settings-words")
		press(key.NameEscape, 0)
		press(key.NameEscape, 0)
		// A small popup, as on a small screen.
		size = image.Pt(900, 560)
		w.Release()
		if w, err = headless.NewWindow(size.X, size.Y); err != nil {
			log.Fatal(err)
		}
		typ("/?")
		shot(look + "-26-help-small")
		press(key.NameEscape, 0)
		press("S", key.ModShift)
		shot(look + "-27-settings-small")
		press(key.NameEscape, 0)
		size = listSize
		w.Release()
		if w, err = headless.NewWindow(size.X, size.Y); err != nil {
			log.Fatal(err)
		}
		// The panel in a narrow room beside the popup: code wraps, a
		// picture is made smaller.
		u.PanelMax = panelNarrow
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		typ("m #neo")
		press("P", key.ModShift)
		shot(look + "-28-narrow-code")
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		typ("#type:picture")
		press("P", key.ModShift)
		shot(look + "-29-narrow-picture")
		press(key.NameLeftArrow, 0)
		press(key.NameLeftArrow, 0)
		shot(look + "-30-narrow-details")
		press(key.NameEscape, 0)
		u.PanelMax = panelMax
		// A text beside its translation, as nuts gives it.
		m.Translator = func(how, text string) (string, popup.Way, error) {
			if text == polish {
				return english, popup.Way{From: "pl", To: "en"}, nil
			}
			return text, popup.Way{From: "en", To: "pl"}, nil
		}
		m.Pair = "en:pl"
		m.Open([]string{"wojtek-work", "wojtek-private"})
		u.Opened()
		frame()
		typ("jutro")
		press("P", key.ModShift)
		if e, ok := m.Current(); ok {
			m.Translation(e)
			time.Sleep(50 * time.Millisecond)
		}
		shot(look + "-31-translation-stacked")
		m.Beside = true
		shot(look + "-32-translation-side-by-side")
		u.PanelMax = panelNarrow
		shot(look + "-33-narrow-side-by-side")
		u.PanelMax = panelMax
		m.Beside = false
		press(key.NameEscape, 0)
		press("S", key.ModShift)
		for m.Set.Row().Is != popup.SetTranslation {
			press(key.NameDownArrow, 0)
		}
		shot(look + "-34-settings-translation")
		press(key.NameEscape, 0)
		m.Translator, m.Pair = nil, ""
	}
}

// A text in Polish, and what nuts makes of it, for the preview of a text
// beside its translation.
const (
	polish  = "Dzień dobry, Jörg.\n\nJutro o dziesiątej przenosimy spotkanie do sali na trzecim piętrze, bo w naszej zwykłej sali wymieniają okna. Proszę zabrać ze sobą wydruk faktury 4711 i notatki z ostatniego tygodnia.\n\nPozdrawiam,\nWojtek"
	english = "Good morning, Jörg.\n\nTomorrow at ten we are moving the meeting to the room on the third floor, because the windows in our usual room are being replaced. Please bring a printout of invoice 4711 and your notes from last week.\n\nBest regards,\nWojtek"
)

// fill makes a small history of the kinds of things people copy.
func fill(s *store.Store, now time.Time) {
	at := now.Add(-3 * time.Hour)
	add := func(n store.New) {
		at = at.Add(7 * time.Minute)
		n.At = at
		if n.Kind == "" {
			n.Kind = store.Classify(n.Content, n.Secret)
		}
		if n.Copier == "" {
			n.Copier = "wojtek-work"
		}
		if _, err := s.Add(n); err != nil {
			log.Fatal(err)
		}
	}
	add(store.New{Content: polish, App: "thunderbird", Title: "Spotkanie jutro - Thunderbird"})
	for i := 0; i < 30; i++ {
		add(store.New{Content: fmt.Sprintf("older entry %d, one of many", i), App: "firefox", Title: "Mozilla Firefox"})
	}
	add(store.New{Content: "Müller GmbH · IBAN DE00 0000 0000 0000 0000 00", App: "outlook", Title: "Re: Rechnung - Outlook", Tags: []string{"pin", "bank"}})
	add(store.New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a", App: "firefox", Title: "Personal access tokens"})
	add(store.New{Content: "personal-vault-key-0042-ffee", App: "keepassxc", Title: "Personal vault - KeePassXC", Tags: []string{"secret"}})
	add(store.New{Kind: store.File, Content: "C:\\Users\\wjk\\Downloads\\offer.pdf\nC:\\Users\\wjk\\Downloads\\Müller Angebot.docx\nC:\\Users\\wjk\\Downloads\\notes.txt", App: "explorer", Title: "Downloads"})
	add(store.New{Content: "Rechnung Müller GmbH\nBetrag 120 EUR\nfällig 2026-12-15", App: "acrobat", Title: "Rechnung-4711.pdf - Adobe Acrobat", Tags: []string{"invoice", "inbox"}})
	add(store.New{Content: "Hi Private, Doc here. This is step 2 of 3, built on nclip 1. The design comes from Wojtek's talk with Doc this evening.\n\nThe popup opens from any app with focus in the search field. Enter pastes the selected entry into the window you came from, at its cursor. Esc hides it. These two focus moments are the first thing every test checks.\n\nKeyboard only; the mouse may work, but it's never needed.", App: "chrome", Title: "Tasks – Roundtable - Google Chrome", Copier: "wojtek-private"})
	add(store.New{Content: "https://github.com/wjk22/neo-clipboard", App: "chrome", Title: "wjk22/neo-clipboard - Google Chrome"})
	add(store.New{Kind: store.Picture, PNG: sample(640, 360), Width: 640, Height: 360, App: "snippingtool", Title: "Tasks – Roundtable - Google Chrome"})
	add(store.New{Content: "// Move moves the selection by a number of entries, as far as the list goes.\nfunc (m *Model) Move(by int) {\n\tm.Selected = max(0, min(len(m.Entries)-1, m.Selected+by))\n\tif m.more && m.Selected >= len(m.Entries)-page/4 {\n\t\tf, err := m.filter()\n\t\tif err != nil {\n\t\t\treturn\n\t\t}\n\t\tf.Before = m.Entries[len(m.Entries)-1].ID\n\t\tolder, err := m.Store.Find(f) // a long comment that runs on and on to show how a line that does not fit is carried over to the next one\n\t\tm.Entries, m.more = append(m.Entries, older...), len(older) == page\n\t}\n}\n", App: "code", Title: "popup.go - neo-clipboard - Visual Studio Code", Tags: []string{"neo"}})
	add(store.New{Content: "error: connection refused", Copier: "kowalski", App: "nclip", Title: "wjk@Ryzen: ~", Tags: []string{"error", "buildlog"}})
	add(store.New{Content: "git remote set-url origin git@github.com:wjk22/neo-clipboard.git", App: "windowsterminal", Title: "wjk@Ryzen: ~/src"})
	// The picture has been read.
	if e, found, _ := s.Unread(0); found {
		s.SetText(e.ID, "Tasks – Roundtable\nnclip 3: text in pictures, and two leftovers\nGröße und Maße für Jörg")
	}
}

// sample is a picture to preview.
func sample(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), &image.Uniform{color.RGBA{0x46, 0x82, 0xb4, 255}}, image.Point{}, draw.Src)
	for i := 0; i < 6; i++ {
		r := image.Rect(40+i*95, 60+i*20, 110+i*95, 300-i*15)
		draw.Draw(img, r, &image.Uniform{color.RGBA{uint8(250 - 30*i), uint8(200 + 8*i), uint8(60 + 30*i), 255}}, image.Point{}, draw.Src)
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}
