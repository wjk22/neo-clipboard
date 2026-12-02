// Package fixture fills a history with made-up entries, for checking how
// nclip behaves when the history is large. The entries are the same on every
// run.
package fixture

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"strings"
	"time"

	"github.com/wjk22/neo-clipboard/internal/store"
)

var (
	words = strings.Fields(`invoice Rechnung error warning connection refused timeout server client request response
		meeting notes agenda Montag Dienstag Angebot Vertrag Müller Schmidt Kalka patent claim filing deadline Frist
		git commit push branch merge rebase docker compose container image volume network firewall rule port
		function return package import const struct interface select insert update delete where order limit
		Düsseldorf Köln Chicago Bangkok street Straße address phone mobile email iban bank transfer amount EUR
		clipboard history search grammar tag copier date number picture link file secret window title`)
	apps    = []string{"firefox", "code", "windowsterminal", "thunderbird", "explorer", "excel", "winword", "acrobat", "nclip"}
	copiers = []string{"wojtek-work", "wojtek-work", "wojtek-work", "wojtek-private", "kowalski", "private", "doc"}
	tags    = []string{"invoice", "error", "buildlog", "myiban", "todo", "patorg", "neo"}
)

// Fill adds n entries, spread evenly over the 400 days before now, oldest
// first, and reports each thousand through progress if it is given.
func Fill(s *store.Store, n int, now time.Time, progress func(done int)) error {
	r := rand.New(rand.NewSource(1))
	word := func() string { return words[r.Intn(len(words))] }
	line := func() string {
		w := make([]string, 3+r.Intn(10))
		for i := range w {
			w[i] = word()
		}
		return strings.Join(w, " ")
	}
	step := 400 * 24 * time.Hour / time.Duration(n) // the time between two entries
	var tiny bytes.Buffer
	for i := 0; i < n; i++ {
		e := store.New{
			At:     now.Add(-time.Duration(n-i) * step),
			Copier: copiers[r.Intn(len(copiers))],
			App:    apps[r.Intn(len(apps))],
			Title:  line(),
		}
		if r.Intn(10) == 0 {
			e.Tags = []string{tags[r.Intn(len(tags))]}
		}
		switch k := r.Intn(100); {
		case k < 70:
			lines := make([]string, 1+r.Intn(3)*r.Intn(15))
			for j := range lines {
				lines[j] = line()
			}
			e.Kind, e.Content = store.Text, strings.Join(lines, "\r\n")
		case k < 80:
			e.Kind, e.Content = store.Link, fmt.Sprintf("https://%s.example.com/%s/%s?id=%d", word(), word(), word(), i)
		case k < 88:
			e.Kind, e.Content = store.File, fmt.Sprintf(`C:\Users\wjk\Documents\%s\%s-%d.pdf`, word(), word(), i)
		case k < 93:
			e.Kind, e.Content = store.Secret, fmt.Sprintf("tok_%016x%016x", r.Uint64(), r.Uint64())
		default:
			img := image.NewRGBA(image.Rect(0, 0, 8, 8))
			for p := range img.Pix {
				img.Pix[p] = uint8(r.Intn(256))
			}
			img.Set(0, 0, color.RGBA{uint8(i), uint8(i >> 8), uint8(i >> 16), 255})
			tiny.Reset()
			if err := png.Encode(&tiny, img); err != nil {
				return err
			}
			e.Kind, e.PNG, e.Width, e.Height = store.Picture, append([]byte{}, tiny.Bytes()...), 8, 8
		}
		if _, err := s.Add(e); err != nil {
			return err
		}
		if progress != nil && (i+1)%1000 == 0 {
			progress(i + 1)
		}
	}
	return nil
}
