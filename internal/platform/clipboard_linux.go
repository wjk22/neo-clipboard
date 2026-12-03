package platform

import (
	"bytes"
	"crypto/rand"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

// The clipboard of a Wayland desktop, through its data-control protocol:
// the compositor tells of every copy and hands out what was copied, and
// takes what nclip offers in its turn, all without a window and without
// the keyboard. KWin has it as ext_data_control_manager_v1; the older name
// of the same thing, which other compositors have, is spoken too.
//
// On Wayland nothing is on the clipboard but an offer: whoever pastes asks
// the program that copied for the bytes. So what nclip puts there it has to
// keep offering, for as long as it is the clipboard's.

const (
	// ownForm is on the clipboard with everything nclip puts there, as the
	// format "nclip" is on Windows.
	ownForm = "application/x-nclip"
	// secretForm is how a password manager says on KDE that a copy is none
	// for a clipboard history: this form, with the content "secret".
	secretForm = "x-kde-passwordManagerHint"
	// emptyForm is on what a clipboard history puts back when the program
	// that copied is gone: KWin takes such a write only while the clipboard
	// is empty, so it never replaces a copy made meanwhile.
	emptyForm = "application/x-kde-onlyReplaceEmpty"
)

// The forms of a text, the one that says what it is first.
var textForms = []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}

// mimeForm is one of the forms in which something is on the clipboard: a name,
// as a MIME type mostly, and the bytes in it.
type mimeForm struct {
	name  string
	bytes []byte
}

// board is nclip at the clipboard.
type board struct {
	w       *wire
	manager uint32
	device  uint32
	maxText int

	// What only watch touches.
	offers    map[uint32][]string // the offers that were announced, and the forms each has
	selection uint32              // the offer that is the clipboard now
	before    uint32              // until this is answered, the desktop tells what was on the clipboard already
	last      *Clip               // the copy of another program that is the clipboard now, to keep it there

	changes atomic.Uint32 // counts the clipboard's changes
	ours    chan struct{} // gets a token when the clipboard turned out to be nclip's own

	mu      sync.Mutex
	sources map[uint32]offered // what nclip offers, until the compositor says it is no longer wanted
	current uint32             // the one of them that is the clipboard now, or 0
}

// offered is one thing nclip put on the clipboard.
type offered struct {
	mark  Mark
	forms []mimeForm
}

// openBoard reaches the desktop's clipboard.
func openBoard(maxText int) (*board, error) {
	w, err := dial()
	if err != nil {
		return nil, err
	}
	registry, all, err := w.globals()
	if err != nil {
		w.conn.Close()
		return nil, err
	}
	seat, hasSeat := all["wl_seat"]
	name, version := "ext_data_control_manager_v1", uint32(1)
	manager, has := all[name]
	if !has {
		name, version = "zwlr_data_control_manager_v1", 2
		manager, has = all[name]
	}
	if !has || !hasSeat {
		w.conn.Close()
		return nil, errors.New("this desktop gives a program no way to watch the clipboard (it has no data-control protocol)")
	}
	b := &board{w: w, maxText: maxText, offers: map[uint32][]string{}, ours: make(chan struct{}, 1), sources: map[uint32]offered{}}
	seatObject, err := w.bind(registry, seat, "wl_seat", 1)
	if err == nil {
		b.manager, err = w.bind(registry, manager, name, version)
	}
	if err == nil {
		b.device = w.id()
		err = w.send(b.manager, 1 /* get_data_device */, b.device, seatObject)
	}
	if err == nil {
		// The desktop first tells what is on the clipboard now, which is no
		// copy that was just made. What it says before it answers this, is
		// that.
		b.before = w.id()
		err = w.send(1, 0 /* sync */, b.before)
	}
	if err != nil {
		w.conn.Close()
		return nil, err
	}
	return b, nil
}

func (b *board) close() { b.w.conn.Close() }

// watch hears every change of the clipboard and calls copied with what is
// there, until the connection ends, which is an error. It also hands out
// what nclip itself has on the clipboard to whoever pastes it.
func (b *board) watch(copied func(Copy)) error {
	for {
		e, err := b.w.next()
		if err != nil {
			return err
		}
		if e.object == b.before && b.before != 0 {
			b.before = 0
			continue
		}
		if e.object == b.device {
			switch e.opcode {
			case 0: // data_offer: forms follow, and then what it is the offer of
				b.offers[e.number()] = nil
			case 1: // selection: the clipboard is another
				b.changes.Add(1)
				b.drop(b.selection)
				b.selection = e.number()
				if b.before != 0 {
					continue // it is no new copy
				}
				last := b.last
				b.last = nil
				if b.selection == 0 {
					// The program that copied is gone, and on Wayland its
					// copy with it: nclip puts it back, as it was.
					if last != nil {
						b.offer(*last, Mark{}, true)
					}
					continue
				}
				if c, ok := b.read(b.selection, b.offers[b.selection]); ok {
					if c.Own {
						select {
						case b.ours <- struct{}{}:
						default:
						}
					} else if !c.Marked && !c.TooLong {
						// What a password manager copied it takes away itself, for good.
						b.last = &Clip{Text: c.Text, HTML: c.HTML, RTF: c.RTF, Files: c.Files, PNG: c.PNG}
					}
					if copied != nil {
						copied(c)
					}
				}
			case 2: // finished
				return errors.New("the desktop took the clipboard away")
			case 3: // primary_selection: what is merely selected, which is no copy
				b.drop(e.number())
			}
			continue
		}
		if forms, is := b.offers[e.object]; is {
			if e.opcode == 0 { // offer: one more form
				b.offers[e.object] = append(forms, e.text())
			}
			continue
		}
		b.mu.Lock()
		source, is := b.sources[e.object]
		b.mu.Unlock()
		if !is {
			continue
		}
		switch e.opcode {
		case 0: // send: someone pastes
			name := e.text()
			to, ok := b.w.descriptor()
			if !ok {
				continue
			}
			var content []byte
			for _, f := range source.forms {
				if f.name == name {
					content = f.bytes
				}
			}
			go hand(to, content)
		case 1: // cancelled: something else was copied
			b.mu.Lock()
			delete(b.sources, e.object)
			if b.current == e.object {
				b.current = 0
			}
			b.mu.Unlock()
			b.w.send(e.object, 1 /* destroy */)
		}
	}
}

// hand writes what is pasted into the pipe of the program that pastes, and
// gives up on one that does not take it.
func hand(to int, content []byte) {
	syscall.SetNonblock(to, true)
	pipe := os.NewFile(uintptr(to), "paste")
	defer pipe.Close()
	pipe.SetWriteDeadline(time.Now().Add(20 * time.Second))
	pipe.Write(content)
}

// drop lets go of an offer that is no longer the clipboard.
func (b *board) drop(offer uint32) {
	if _, is := b.offers[offer]; is {
		delete(b.offers, offer)
		b.w.send(offer, 1 /* destroy */)
	}
}

// receive asks the program that copied for one form of its copy: at most
// limit bytes of it, or all of it if limit is 0. more says that there was
// more. A program that does not answer in time gives nothing.
func (b *board) receive(offer uint32, name string, limit int, patience time.Duration) (content []byte, more bool, err error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, false, err
	}
	defer r.Close()
	// Fd makes the end the other program writes to a blocking one, which is
	// how it expects it.
	err = b.w.send(offer, 0 /* receive */, name, fd(w.Fd()))
	w.Close()
	if err != nil {
		return nil, false, err
	}
	r.SetReadDeadline(time.Now().Add(patience))
	var from io.Reader = r
	if limit > 0 {
		from = io.LimitReader(r, int64(limit)+1)
	}
	if content, err = io.ReadAll(from); err != nil {
		return nil, false, err
	}
	if limit > 0 && len(content) > limit {
		return content[:limit], true, nil
	}
	return content, false, nil
}

// read takes a copy off the clipboard: files, or a text, or a picture, in
// this order, as on Windows. A text of more than the limit is not taken:
// TooLong says so. Only when the text is taken are its HTML and RTF asked
// for.
func (b *board) read(offer uint32, forms []string) (c Copy, ok bool) {
	c.At = time.Now()
	has := func(name string) bool { return slices.Contains(forms, name) }
	if has(ownForm) {
		c.Own = true
		return c, true
	}
	if has(emptyForm) {
		return c, false // another clipboard history put back what was copied before: no new copy
	}
	const soon, long = 3 * time.Second, 30 * time.Second
	if has(secretForm) {
		hint, _, _ := b.receive(offer, secretForm, 16, soon)
		c.Marked = string(hint) == "secret"
	}
	if has("text/uri-list") {
		if list, more, err := b.receive(offer, "text/uri-list", 1<<20, soon); err == nil && !more {
			if c.Files = filesOf(string(list)); c.Files != nil {
				return c, true
			}
		}
	}
	for _, name := range textForms {
		if !has(name) {
			continue
		}
		raw, more, err := b.receive(offer, name, b.maxText, soon)
		if err != nil {
			break
		}
		if more {
			c.TooLong = true
			return c, true
		}
		c.Text = DecodeInput(upToZero(raw))
		break
	}
	if strings.TrimSpace(c.Text) != "" {
		limit := RichLimit(b.maxText)
		if has("text/html") {
			switch raw, more, err := b.receive(offer, "text/html", limit, soon); {
			case more:
				c.LeftOut = append(c.LeftOut, "HTML")
			case err == nil && len(raw) > 0:
				c.HTML = htmlFormat([]byte(DecodeInput(upToZero(raw))))
			}
		}
		for _, name := range []string{"text/rtf", "application/rtf", "text/richtext"} {
			if !has(name) {
				continue
			}
			switch raw, more, err := b.receive(offer, name, limit, soon); {
			case more:
				c.LeftOut = append(c.LeftOut, "RTF")
			case err == nil:
				c.RTF = upToZero(raw)
			}
			break
		}
		return c, true
	}
	c.Text = ""
	// Most programs offer a PNG; another kind of picture is made one.
	if has("image/png") {
		if file, _, err := b.receive(offer, "image/png", 0, long); err == nil {
			if w, h, err := pngSize(file); err == nil {
				c.PNG, c.Width, c.Height = file, w, h
				return c, true
			}
		}
	}
	for _, name := range []string{"image/bmp", "image/jpeg", "image/webp", "image/tiff", "image/gif"} {
		if !has(name) {
			continue
		}
		file, _, err := b.receive(offer, name, 0, long)
		if err != nil {
			continue
		}
		if img, _, err := image.Decode(bytes.NewReader(file)); err == nil {
			var out bytes.Buffer
			if png.Encode(&out, img) == nil {
				c.PNG, c.Width, c.Height = out.Bytes(), img.Bounds().Dx(), img.Bounds().Dy()
				return c, true
			}
		}
	}
	return c, false
}

// filesOf reads a list of addresses as a file manager puts it on the
// clipboard. It is a copy of files only if every one of them is a file.
func filesOf(list string) (paths []string) {
	for _, line := range strings.FieldsFunc(list, func(r rune) bool { return r == '\r' || r == '\n' }) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || u.Path == "" {
			return nil
		}
		paths = append(paths, u.Path)
	}
	return paths
}

// put makes a Clip the clipboard, and waits until the desktop says it is.
func (b *board) put(c Clip) (Mark, error) {
	var mark Mark
	if _, err := rand.Read(mark[:]); err != nil {
		return mark, err
	}
	select {
	case <-b.ours: // from an earlier one
	default:
	}
	if err := b.offer(c, mark, false); err != nil {
		return mark, err
	}
	select {
	case <-b.ours:
		return mark, nil
	case <-time.After(2 * time.Second):
		return mark, errors.New("the desktop did not take it onto the clipboard")
	}
}

// offer asks the desktop to make a Clip the clipboard: always, or only if
// the clipboard is empty.
func (b *board) offer(c Clip, mark Mark, ifEmpty bool) error {
	forms := clipForms(c, mark)
	if ifEmpty {
		forms = append(forms, mimeForm{emptyForm, nil})
	}
	source := b.w.id()
	err := b.w.send(b.manager, 0 /* create_data_source */, source)
	for _, f := range forms {
		if err == nil {
			err = b.w.send(source, 0 /* offer */, f.name)
		}
	}
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.sources[source] = offered{mark, forms}
	b.current = source
	b.mu.Unlock()
	return b.w.send(b.device, 0 /* set_selection */, source)
}

// mine reports whether the clipboard is still nclip's write with a mark:
// nil if it is.
func (b *board) mine(mark Mark) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.current == 0 || b.sources[b.current].mark != mark {
		return errChanged
	}
	return nil
}

// clipForms are the forms a Clip is offered in. nclip's marker, which holds
// the write's mark, and what keeps a private copy out of KDE's own
// clipboard history come first.
func clipForms(c Clip, mark Mark) []mimeForm {
	text := func(s string) (forms []mimeForm) {
		for _, name := range textForms {
			forms = append(forms, mimeForm{name, []byte(s)})
		}
		return forms
	}
	forms := []mimeForm{{ownForm, mark[:]}}
	if c.Private {
		forms = append(forms, mimeForm{secretForm, []byte("secret")})
	}
	switch {
	case len(c.Files) > 0:
		// The files for programs that take files, their paths for the rest.
		var list []string
		for _, path := range c.Files {
			list = append(list, (&url.URL{Scheme: "file", Path: path}).String())
		}
		forms = append(forms,
			mimeForm{"text/uri-list", []byte(strings.Join(list, "\r\n") + "\r\n")},
			mimeForm{"x-special/gnome-copied-files", []byte("copy\n" + strings.Join(list, "\n"))})
		forms = append(forms, text(strings.Join(c.Files, "\n"))...)
	case c.PNG != nil:
		forms = append(forms, mimeForm{"image/png", c.PNG})
	default:
		if len(c.HTML) > 0 {
			forms = append(forms, mimeForm{"text/html", htmlPlain(c.HTML)})
		}
		if len(c.RTF) > 0 {
			forms = append(forms, mimeForm{"text/rtf", c.RTF}, mimeForm{"application/rtf", c.RTF})
		}
		forms = append(forms, text(c.Text)...)
	}
	return forms
}
