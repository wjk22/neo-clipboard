package platform

import (
	"bytes"
	"encoding/hex"
	"errors"
	"image"
	"image/png"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// desktop is a made-up compositor at the other end of a board's connection:
// it offers copies the way KWin's data-control does, hands out their forms
// when the board asks, and takes what the board puts on the clipboard.
type desktop struct {
	t    *testing.T
	w    *wire
	b    *board
	got  chan Copy
	next uint32

	mu     sync.Mutex
	offers map[uint32]map[string][]byte // what each offer holds, by form
	put    map[uint32][]string          // the forms of what the board offers
	mute   map[string]bool              // the forms no program hands out: whoever asks, waits
	pipes  []*os.File                   // where they wait
	slow   bool                         // what the board puts on the clipboard gets there only with take
	asked  uint32                       // what the board asked last to be the clipboard
	gone   bool                         // the copies are not to stay when their program is gone
}

const device, manager = 3, 2

func newDesktop(t *testing.T, maxText int) *desktop {
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	end := func(fd int) *wire {
		f := os.NewFile(uintptr(fd), "wayland")
		defer f.Close()
		conn, err := net.FileConn(f)
		if err != nil {
			t.Fatal(err)
		}
		return &wire{conn: conn.(*net.UnixConn), last: device}
	}
	d := &desktop{t: t, w: end(pair[0]), got: make(chan Copy, 8), next: 0xff000000,
		offers: map[uint32]map[string][]byte{}, put: map[uint32][]string{}, mute: map[string]bool{}}
	d.b = &board{w: end(pair[1]), manager: manager, device: device, maxText: maxText, soon: time.Second,
		offers: map[uint32][]string{}, sources: map[uint32]offered{}}
	t.Cleanup(func() { d.w.conn.Close(); d.b.close() })
	go d.b.watch(func(c Copy) bool {
		d.got <- c
		d.mu.Lock()
		defer d.mu.Unlock()
		return !d.gone
	})
	go d.serve()
	return d
}

// serve answers the board's requests.
func (d *desktop) serve() {
	for {
		e, err := d.w.next()
		if err != nil {
			return
		}
		d.mu.Lock()
		forms, offered := d.offers[e.object]
		_, source := d.put[e.object]
		d.mu.Unlock()
		switch {
		case offered && e.opcode == 0: // receive
			name := e.text()
			to, ok := d.w.descriptor()
			if !ok {
				d.t.Error("a form was asked for without a pipe to write it to")
				continue
			}
			pipe := os.NewFile(uintptr(to), "pipe")
			d.mu.Lock()
			mute := d.mute[name]
			if mute {
				d.pipes = append(d.pipes, pipe)
			}
			d.mu.Unlock()
			if !mute {
				pipe.Write(forms[name])
				pipe.Close()
			}
		case e.object == manager && e.opcode == 0: // create_data_source
			d.mu.Lock()
			d.put[e.number()] = nil
			d.mu.Unlock()
		case source && e.opcode == 0: // offer
			d.mu.Lock()
			d.put[e.object] = append(d.put[e.object], e.text())
			d.mu.Unlock()
		case e.object == device && e.opcode == 0: // set_selection: it is the clipboard, and the board is told like everyone
			source := e.number()
			d.mu.Lock()
			slow := d.slow
			d.asked = source
			d.mu.Unlock()
			if !slow {
				d.take(source)
			}
		}
	}
}

// take makes what the board offered the clipboard.
func (d *desktop) take(source uint32) {
	d.mu.Lock()
	names := d.put[source]
	d.mu.Unlock()
	forms := map[string][]byte{}
	for _, name := range names {
		forms[name] = nil
	}
	d.copy(forms, names...)
}

// waiting is what the board asked to be the clipboard and is not yet.
func (d *desktop) waiting() uint32 {
	for tries := 0; tries < 500; tries++ {
		d.mu.Lock()
		asked := d.asked
		d.mu.Unlock()
		if asked != 0 {
			return asked
		}
		time.Sleep(10 * time.Millisecond)
	}
	d.t.Fatal("the board asked for nothing")
	return 0
}

// copy puts something on the clipboard, in the forms given, in their order.
func (d *desktop) copy(forms map[string][]byte, order ...string) {
	d.mu.Lock()
	d.next++
	offer := d.next
	d.offers[offer] = forms
	d.mu.Unlock()
	d.w.send(device, 0 /* data_offer */, offer)
	for _, name := range order {
		d.w.send(offer, 0 /* offer */, name)
	}
	d.w.send(device, 1 /* selection */, offer)
}

func (d *desktop) copied() Copy {
	select {
	case c := <-d.got:
		return c
	case <-time.After(5 * time.Second):
		d.t.Fatal("no copy was heard")
		return Copy{}
	}
}

func TestCopiesOnWayland(t *testing.T) {
	d := newDesktop(t, 1000)

	// A text, as a browser copies it: with its HTML, which is kept in the
	// history's one form of it.
	d.copy(map[string][]byte{"text/html": []byte("<b>Umsatz</b>"), "text/plain;charset=utf-8": []byte("Umsatz"), "TEXT": []byte("?")},
		"text/html", "TEXT", "text/plain;charset=utf-8")
	if c := d.copied(); c.Text != "Umsatz" || string(htmlPlain(c.HTML)) != "<b>Umsatz</b>" || c.Own || c.Files != nil {
		t.Errorf("a text with HTML: %q, %q", c.Text, c.HTML)
	}

	// Files, as a file manager copies them: their paths, and not the text
	// it offers beside them.
	d.copy(map[string][]byte{"text/uri-list": []byte("file:///home/wjk/a%20b.txt\r\nfile:///tmp/c.png\r\n"), "text/plain": []byte("a b.txt c.png")},
		"text/uri-list", "text/plain")
	if c := d.copied(); !reflect.DeepEqual(c.Files, []string{"/home/wjk/a b.txt", "/tmp/c.png"}) || c.Text != "" {
		t.Errorf("files: %q, text %q", c.Files, c.Text)
	}

	// A picture.
	var file bytes.Buffer
	png.Encode(&file, image.NewRGBA(image.Rect(0, 0, 7, 5)))
	d.copy(map[string][]byte{"image/png": file.Bytes()}, "image/png")
	if c := d.copied(); !bytes.Equal(c.PNG, file.Bytes()) || c.Width != 7 || c.Height != 5 {
		t.Errorf("a picture: %d bytes, %d×%d", len(c.PNG), c.Width, c.Height)
	}

	// A text over the limit is not taken, and its HTML not asked for.
	d.copy(map[string][]byte{"text/plain": []byte(strings.Repeat("x", 1001)), "text/html": nil}, "text/plain", "text/html")
	if c := d.copied(); !c.TooLong || c.Text != "" || c.HTML != nil {
		t.Errorf("a text over the limit: too long %v, %d bytes", c.TooLong, len(c.Text))
	}

	// What a password manager marks is told so.
	d.copy(map[string][]byte{secretForm: []byte("secret"), "text/plain": []byte("hunter2")}, secretForm, "text/plain")
	if c := d.copied(); !c.Marked || c.Text != "hunter2" {
		t.Errorf("a marked copy: marked %v, %q", c.Marked, c.Text)
	}

	// A mark that can't be read is one that may say "secret": the program
	// does not hand it out, hands out nothing, or more than a mark is long.
	// The text it does hand out is no ordinary copy for that.
	d.mu.Lock()
	d.mute[secretForm] = true
	d.mu.Unlock()
	d.copy(map[string][]byte{secretForm: []byte("secret"), "text/plain": []byte("hunter3")}, secretForm, "text/plain")
	if c := d.copied(); !c.Marked || c.Text != "hunter3" {
		t.Errorf("a mark that is not handed out: marked %v, %q", c.Marked, c.Text)
	}
	d.mu.Lock()
	d.mute[secretForm] = false
	d.mu.Unlock()
	for _, hint := range []string{"", "secret and then some more"} {
		d.copy(map[string][]byte{secretForm: []byte(hint), "text/plain": []byte("hunter4")}, secretForm, "text/plain")
		if c := d.copied(); !c.Marked || c.Text != "hunter4" {
			t.Errorf("a mark that reads %q: marked %v, %q", hint, c.Marked, c.Text)
		}
	}
	// One that was read and says something else is none.
	d.copy(map[string][]byte{secretForm: []byte("public"), "text/plain": []byte("Umsatz")}, secretForm, "text/plain")
	if c := d.copied(); c.Marked || c.Text != "Umsatz" {
		t.Errorf("a mark that says something else: marked %v, %q", c.Marked, c.Text)
	}
}

func TestOwnWritesOnWayland(t *testing.T) {
	d := newDesktop(t, 0)
	mark, err := d.b.put(Clip{Text: "from nclip", HTML: htmlFormat([]byte("<i>from nclip</i>")), Private: true})
	if err != nil {
		t.Fatal(err)
	}
	// The watcher hears its own write as one, and records nothing of it.
	if c := d.copied(); !c.Own {
		t.Errorf("nclip's own write was heard as a copy: %+v", c)
	}
	if err := d.b.mine(mark); err != nil {
		t.Errorf("right after the write: %v", err)
	}
	d.mu.Lock()
	var source uint32
	var forms []string
	for source, forms = range d.put {
	}
	d.mu.Unlock()
	if want := []string{ownForm, writeForm + hex.EncodeToString(mark[:]), secretForm, "text/html", "text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING"}; !reflect.DeepEqual(forms, want) {
		t.Errorf("offered as %q", forms)
	}

	// A program pastes: it gets the form it asks for through its pipe.
	r, w, _ := os.Pipe()
	d.w.send(source, 0 /* send */, "text/html", fd(w.Fd()))
	w.Close()
	r.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, 100)
	n, _ := r.Read(got)
	if string(got[:n]) != "<i>from nclip</i>" {
		t.Errorf("pasted as HTML: %q", got[:n])
	}

	// Something else is copied: the write is no longer the clipboard, from
	// the moment the desktop says so, and not only when it tells nclip that
	// its offer is no longer wanted.
	d.copy(map[string][]byte{"text/plain": []byte("other")}, "text/plain")
	if c := d.copied(); c.Text != "other" {
		t.Errorf("the next copy: %q", c.Text)
	}
	if d.b.mine(mark) == nil {
		t.Error("the write still counts as the clipboard after another copy")
	}
	d.w.send(source, 1 /* cancelled */)

	// A program that asks for it now gets nothing, and does not wait: its
	// pipe is closed. The next write is handed out through its own pipe.
	late, w, _ := os.Pipe()
	d.w.send(source, 0 /* send */, "text/html", fd(w.Fd()))
	w.Close()
	late.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, err := late.Read(got); n != 0 || err != io.EOF {
		t.Errorf("asked for a write that is no longer offered: %q, %v", got[:n], err)
	}
	if _, err := d.b.put(Clip{Text: "the next one"}); err != nil {
		t.Fatal(err)
	}
	d.copied()
	d.mu.Lock()
	next := d.asked
	d.mu.Unlock()
	r, w, _ = os.Pipe()
	d.w.send(next, 0 /* send */, "text/plain", fd(w.Fd()))
	w.Close()
	r.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, _ = r.Read(got); string(got[:n]) != "the next one" {
		t.Errorf("the next write pasted: %q", got[:n])
	}
}

// A write is on the clipboard when the desktop says that this very write
// is, by its mark. Another write of nclip, an earlier one or that of another
// run, is not it; and what is copied after it ends it.
func TestAWriteIsKnownByItsMark(t *testing.T) {
	d := newDesktop(t, 0)
	d.mu.Lock()
	d.slow = true
	d.mu.Unlock()
	type written struct {
		mark Mark
		err  error
	}
	done := make(chan written, 1)
	go func() {
		mark, err := d.b.put(Clip{Text: "this one"})
		done <- written{mark, err}
	}()
	source := d.waiting()

	// Meanwhile the clipboard becomes a write of another nclip, and one of a
	// version that names no mark.
	other := writeForm + strings.Repeat("ab", 16)
	d.copy(map[string][]byte{ownForm: nil, other: nil, "text/plain": []byte("another run's")}, ownForm, other, "text/plain")
	if c := d.copied(); !c.Own {
		t.Errorf("another run's write was heard as a copy: %+v", c)
	}
	d.copy(map[string][]byte{ownForm: nil, "text/plain": []byte("an old one's")}, ownForm, "text/plain")
	if c := d.copied(); !c.Own {
		t.Errorf("an old run's write was heard as a copy: %+v", c)
	}
	select {
	case w := <-done:
		t.Fatalf("the write counted as on the clipboard when another one was: %v", w.err)
	case <-time.After(100 * time.Millisecond):
	}

	// Now it is this one.
	d.take(source)
	d.copied()
	w := <-done
	if w.err != nil {
		t.Fatal(w.err)
	}
	if err := d.b.mine(w.mark); err != nil {
		t.Errorf("right after the write: %v", err)
	}
	var none Mark
	if d.b.mine(none) == nil {
		t.Error("a write without a mark counts as the one on the clipboard")
	}

	// Something is copied before the paste: nothing is typed.
	sequence := d.b.changes.Load()
	d.copy(map[string][]byte{"text/plain": []byte("copied meanwhile")}, "text/plain")
	d.copied()
	sent := 0
	typing := plasmaTyping{watched: func() bool { return true }, front: func() string { return "kate" }, leave: func() error { return nil },
		sequence: d.b.changes.Load, mine: d.b.mine, send: func() error { sent++; return nil }, wait: func(time.Duration) {}}
	if err := typing.paste("kate", sequence, w.mark); !errors.Is(err, errChanged) || sent != 0 {
		t.Errorf("after another copy: %v, typed %d times", err, sent)
	}

	// A write the desktop does not take is none: put says so.
	if _, err := d.b.put(Clip{Text: "never taken"}); err == nil {
		t.Error("a write the desktop did not take counted as on the clipboard")
	}
}

// Ctrl+V is typed into the window the popup was called from, and only when
// nclip knows that this window is in front: that the desktop lets it type
// says nothing about where the keys go.
func TestPasteOnPlasma(t *testing.T) {
	var mark Mark
	type desk struct {
		watched       bool
		front         string
		then          string // the window in front once nclip has the leave to type
		refused       bool
		changed       bool
		sequence      uint32
		asked, sent   int
		unwatchedThen bool
	}
	typing := func(d *desk) plasmaTyping {
		return plasmaTyping{
			watched: func() bool { return d.watched },
			front:   func() string { return d.front },
			leave: func() error {
				d.asked++
				if d.refused {
					return ErrRefused
				}
				if d.then != "" {
					d.front = d.then
				}
				if d.unwatchedThen {
					d.watched = false
				}
				return nil
			},
			sequence: func() uint32 { return d.sequence },
			mine: func(Mark) error {
				if d.changed {
					return errChanged
				}
				return nil
			},
			send: func() error { d.sent++; return nil },
			wait: func(time.Duration) {},
		}
	}
	for name, c := range map[string]struct {
		desk   desk
		target string
		want   error
		asked  int
		sent   int
	}{
		"the window is in front":               {desk{watched: true, front: "kate"}, "kate", nil, 1, 1},
		"KWin does not tell what is in front":  {desk{front: "kate"}, "kate", errNoTarget, 0, 0},
		"the popup was called from no window":  {desk{watched: true, front: "kate"}, "", errNoTarget, 0, 0},
		"neither":                              {desk{}, "", errNoTarget, 0, 0},
		"another window is in front":           {desk{watched: true, front: "firefox"}, "kate", errFront, 1, 0},
		"another one came during the question": {desk{watched: true, front: "kate", then: "firefox"}, "kate", errFront, 1, 0},
		"KWin went silent during the question": {desk{watched: true, front: "kate", unwatchedThen: true}, "kate", errNoTarget, 1, 0},
		"the person said no":                   {desk{watched: true, front: "kate", refused: true}, "kate", ErrRefused, 1, 0},
		"the clipboard is another write":       {desk{watched: true, front: "kate", changed: true}, "kate", errChanged, 1, 0},
		"the clipboard changed":                {desk{watched: true, front: "kate", sequence: 8}, "kate", errChanged, 1, 0},
	} {
		d := c.desk
		err := typing(&d).paste(c.target, 0, mark)
		if !errors.Is(err, c.want) || err == nil != (c.want == nil) || d.asked != c.asked || d.sent != c.sent {
			t.Errorf("%s: %v, asked %d times, typed %d times", name, err, d.asked, d.sent)
		}
	}
}

// On Wayland a copy is gone with the program that made it. nclip puts it
// back, as it was copied, marked as a write that only fills an empty
// clipboard; what a password manager copied stays gone.
func TestCopyOutlivesItsProgram(t *testing.T) {
	d := newDesktop(t, 0)
	gone := func() { d.w.send(device, 1 /* selection */, uint32(0)) }
	offers := func() int {
		d.mu.Lock()
		defer d.mu.Unlock()
		return len(d.put)
	}

	d.copy(map[string][]byte{"text/plain": []byte("kept"), "text/html": []byte("<b>kept</b>")}, "text/html", "text/plain")
	if c := d.copied(); c.Text != "kept" {
		t.Fatalf("copied: %+v", c)
	}
	gone()
	if c := d.copied(); !c.Own {
		t.Fatalf("what nclip put back was heard as a copy: %+v", c)
	}
	d.mu.Lock()
	var forms []string
	for _, forms = range d.put {
	}
	d.mu.Unlock()
	if want := []string{ownForm, "text/html", "text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "TEXT", "STRING", emptyForm}; !reflect.DeepEqual(forms, want) {
		t.Errorf("put back as %q", forms)
	}

	// nclip's own write is not put back a second time, and neither is the
	// copy of a password manager, or one another clipboard history put back.
	gone()
	d.copy(map[string][]byte{"text/plain": []byte("hunter2"), secretForm: []byte("secret")}, "text/plain", secretForm)
	if c := d.copied(); !c.Marked {
		t.Fatalf("a password manager's copy: %+v", c)
	}
	gone()
	d.copy(map[string][]byte{"text/plain": []byte("kept"), emptyForm: nil}, "text/plain", emptyForm)
	gone()
	d.copy(map[string][]byte{"text/plain": []byte("next")}, "text/plain")
	if c := d.copied(); c.Text != "next" {
		t.Errorf("after what another history put back: %+v", c)
	}
	if n := offers(); n != 1 {
		t.Errorf("nclip put something on the clipboard %d times", n)
	}

	// And neither is a copy the watcher says is not to stay: a secret it
	// found, a copy made while it is paused, one of a program it ignores.
	d.mu.Lock()
	d.gone = true
	d.mu.Unlock()
	d.copy(map[string][]byte{"text/plain": []byte("s3cr3t-Pa55w0rd!")}, "text/plain")
	if c := d.copied(); c.Text != "s3cr3t-Pa55w0rd!" {
		t.Fatalf("copied: %+v", c)
	}
	gone()
	d.mu.Lock()
	d.gone = false
	d.mu.Unlock()
	d.copy(map[string][]byte{"text/plain": []byte("after it")}, "text/plain")
	if c := d.copied(); c.Text != "after it" {
		t.Errorf("after a copy that is not to stay: %+v", c)
	}
	if n := offers(); n != 1 {
		t.Errorf("a copy that is not to stay was put back: nclip put something on the clipboard %d times", n)
	}
}

func TestClipFormsOnWayland(t *testing.T) {
	names := func(c Clip) (out []string) {
		for _, f := range clipForms(c, Mark{}) {
			out = append(out, f.name)
		}
		return out
	}
	files := clipForms(Clip{Files: []string{"/home/wjk/a b.txt", "/tmp/c.png"}}, Mark{})
	if string(files[1].bytes) != "file:///home/wjk/a%20b.txt\r\nfile:///tmp/c.png\r\n" || files[1].name != "text/uri-list" {
		t.Errorf("files as %s: %q", files[1].name, files[1].bytes)
	}
	if got := filesOf(string(files[1].bytes)); !reflect.DeepEqual(got, []string{"/home/wjk/a b.txt", "/tmp/c.png"}) {
		t.Errorf("and back: %q", got)
	}
	if got := filesOf("https://example.org/a\r\n"); got != nil {
		t.Errorf("a link is no file: %q", got)
	}
	if got := names(Clip{PNG: []byte{1}}); !reflect.DeepEqual(got, []string{ownForm, "image/png"}) {
		t.Errorf("a picture as %q", got)
	}
}

func TestHotkeyForThePortal(t *testing.T) {
	for typed, want := range map[string]string{"Ctrl+`": "CTRL+grave", "ctrl+alt+v": "CTRL+ALT+v", "Win+Shift+C": "SHIFT+LOGO+c", "Ctrl+F12": "CTRL+F12", "Alt+Space": "ALT+space"} {
		h, err := ParseHotkey(typed)
		if err != nil {
			t.Fatal(err)
		}
		if got := trigger(h); got != want {
			t.Errorf("%s is %s to the portal, not %s", typed, got, want)
		}
	}
}

func TestKeyFile(t *testing.T) {
	key := bytes.Repeat([]byte{0xa7}, 32)
	file, err := Protect(key)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Unprotect(file); err != nil || !bytes.Equal(got, key) {
		t.Errorf("the key back from its file: %x, %v", got, err)
	}
	// A key file from Windows is one only that Windows login can read.
	if _, err := Unprotect([]byte{1, 0, 0, 0, 0xd0, 0x8c, 0x9d, 0xdf}); err == nil {
		t.Error("a key file from Windows was read as one of Linux")
	}
}
