package platform

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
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
	// writeForm, with a write's mark behind it, is the name of one more form
	// of that write: the desktop tells the forms of what is on the clipboard,
	// and by this one nclip knows which of its writes that is without asking
	// anyone for a form's content.
	writeForm = ownForm + ";write="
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
	soon    time.Duration // how long a program is given to hand out a text or a mark of its copy

	// What only watch touches.
	offers    map[uint32][]string // the offers that were announced, and the forms each has
	selection uint32              // the offer that is the clipboard now
	before    uint32              // until this is answered, the desktop tells what was on the clipboard already
	last      *Clip               // the copy of another program that is the clipboard now, to keep it there

	changes atomic.Uint32 // counts the clipboard's changes

	mu      sync.Mutex
	sources map[uint32]offered // what nclip offers, until the compositor says it is no longer wanted
	past    map[uint32]bool    // what nclip offered and no longer does, until the number is another offer's
	holds   Mark               // the write of nclip that the clipboard is now, as the desktop told it,
	held    bool               // if it is one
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
	b := &board{w: w, maxText: maxText, soon: 3 * time.Second, offers: map[uint32][]string{}, sources: map[uint32]offered{}}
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

func (b *board) close() {
	b.w.conn.Close()
	for _, pipe := range b.w.fds {
		syscall.Close(pipe)
	}
}

// watch hears every change of the clipboard and calls copied with what is
// there, until the connection ends, which is an error. It also hands out
// what nclip itself has on the clipboard to whoever pastes it.
//
// copied says whether the copy may stay on the clipboard when its program is
// gone: only then is it kept to be put back. Without copied nothing is read
// off the clipboard at all: that is a run which only holds something there.
func (b *board) watch(copied func(Copy) bool) error {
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
				// Which write of nclip the clipboard is now, if it is one:
				// with every change that is asked anew.
				mark, own := written(b.offers[b.selection])
				b.mu.Lock()
				b.holds, b.held = mark, own
				b.mu.Unlock()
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
				if copied == nil {
					continue
				}
				c, ok := b.read(b.selection, b.offers[b.selection])
				if !ok {
					continue
				}
				// What a password manager copied it takes away itself, for
				// good; and so does what copied says is not to stay: a
				// secret, a copy that is not recorded.
				if copied(c) && !c.Own && !c.Marked && !c.TooLong {
					b.last = &Clip{Text: c.Text, HTML: c.HTML, RTF: c.RTF, Files: c.Files, PNG: c.PNG}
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
		past := b.past[e.object]
		b.mu.Unlock()
		if !is {
			// Someone asks for a write that is no longer offered: the pipe
			// that came with the asking is closed, so that nobody waits at
			// it and the next asking gets its own.
			if past && e.opcode == 0 {
				if to, ok := b.w.descriptor(); ok {
					syscall.Close(to)
				}
			}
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
			if b.past == nil {
				b.past = map[uint32]bool{}
			}
			b.past[e.object] = true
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
	const long = 30 * time.Second
	soon := b.soon
	if has(secretForm) {
		// Only a hint that was read, whole, and says something else makes
		// no secret of the copy. One that can't be read is one that may
		// say "secret".
		hint, more, err := b.receive(offer, secretForm, 16, soon)
		c.Marked = err != nil || more || len(hint) == 0 || string(hint) == "secret"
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

// put makes a Clip the clipboard, and waits until the desktop says that
// the clipboard is this very write: another write of nclip, an earlier one
// or that of another run, is not it.
func (b *board) put(c Clip) (Mark, error) {
	var mark Mark
	if _, err := rand.Read(mark[:]); err != nil {
		return mark, err
	}
	if err := b.offer(c, mark, false); err != nil {
		return mark, err
	}
	for waited := 0; b.mine(mark) != nil; waited++ {
		if waited == 400 {
			return mark, errors.New("the desktop did not take it onto the clipboard")
		}
		time.Sleep(5 * time.Millisecond)
	}
	return mark, nil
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
	delete(b.past, source)
	b.mu.Unlock()
	return b.w.send(b.device, 0 /* set_selection */, source)
}

// mine reports whether the clipboard is nclip's write with a mark: nil if
// it is. It goes by what the desktop said the clipboard is, not by what
// nclip asked it to be, and every change of the clipboard is asked anew.
func (b *board) mine(mark Mark) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.held || b.holds != mark {
		return errChanged
	}
	return nil
}

// written is the mark of the write of nclip that has these forms, if they
// are those of one.
func written(forms []string) (mark Mark, ok bool) {
	for _, name := range forms {
		if text, is := strings.CutPrefix(name, writeForm); is {
			if n, err := hex.Decode(mark[:], []byte(text)); err == nil && n == len(mark) && len(text) == 2*len(mark) {
				return mark, true
			}
		}
	}
	return Mark{}, false
}

// clipForms are the forms a Clip is offered in. nclip's marker, which holds
// the write's mark, the form that names it, and what keeps a private copy
// out of KDE's own clipboard history come first. What is put back for a
// program that is gone has no mark: nobody waits for it.
func clipForms(c Clip, mark Mark) []mimeForm {
	text := func(s string) (forms []mimeForm) {
		for _, name := range textForms {
			forms = append(forms, mimeForm{name, []byte(s)})
		}
		return forms
	}
	forms := []mimeForm{{ownForm, mark[:]}}
	if mark != (Mark{}) {
		forms = append(forms, mimeForm{writeForm + hex.EncodeToString(mark[:]), nil})
	}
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
