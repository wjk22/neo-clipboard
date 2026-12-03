//go:build darwin && cgo

package platform

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
)

// These tests use pasteboards of their own, with names nothing else knows:
// the clipboard is the user's, and is not touched.
func scratchBoard(t *testing.T) pasteboard {
	t.Helper()
	p := named(fmt.Sprintf("net.sn-s.nclip.test.%d.%s", os.Getpid(), hex.EncodeToString(make32()[:6])))
	t.Cleanup(func() { p.release() })
	return p
}

func TestWhatNclipWritesItReadsAsItsOwn(t *testing.T) {
	p := scratchBoard(t)
	before := p.count()
	mark, other := Mark{1, 2, 3}, Mark{9}
	count, err := p.write(Clip{Text: "a text of nclip's"}, mark)
	if err != nil || count == before {
		t.Fatalf("the write: %v, the count went from %d to %d", err, before, count)
	}
	if p.count() != count {
		t.Errorf("the count is %d right after a write that said %d", p.count(), count)
	}
	if err := p.mine(mark); err != nil {
		t.Errorf("its own mark: %v", err)
	}
	if err := p.mine(other); err == nil {
		t.Error("another write's mark counted as this one's")
	}
	c, at, ok := p.read(0)
	if !ok || !c.Own || c.Text != "" || at != count {
		t.Errorf("nclip's own write was read as a copy: %+v, ok %v, count %d", c, ok, at)
	}
	// Something else is copied: the mark is no longer there.
	if !testCopy(p, "public.utf8-plain-text", []byte("someone else's")) {
		t.Fatal("the test could not write to its pasteboard")
	}
	if err := p.mine(mark); err == nil {
		t.Error("the mark still counted after another copy")
	}
	if p.count() == count {
		t.Error("another copy left the count as it was")
	}
}

func TestCopiesOnAMac(t *testing.T) {
	p := scratchBoard(t)
	picture := func() []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 5, 3))
		img.Set(1, 1, color.NRGBA{200, 10, 10, 255})
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}()

	// A plain text.
	testCopy(p, "public.utf8-plain-text", []byte("plain"))
	if c, _, ok := p.read(0); !ok || c.Text != "plain" || c.Marked || c.Own || c.App != "" || c.HTML != nil || c.RTF != nil {
		t.Errorf("a plain text: %+v, ok %v", c, ok)
	}
	// A text with its HTML and RTF, which are kept as they were copied.
	testCopy(p, "public.utf8-plain-text", []byte("rich"), "public.html", []byte("<b>rich</b>"), "public.rtf", []byte(`{\rtf1 rich}`))
	c, _, ok := p.read(0)
	if !ok || c.Text != "rich" || !strings.Contains(string(htmlPlain(c.HTML)), "<b>rich</b>") || string(c.RTF) != `{\rtf1 rich}` {
		t.Errorf("a rich text: %+v, ok %v", c, ok)
	}
	// What a password manager flags is marked, by either flag and by the
	// one 1Password had of its own.
	for _, flag := range []string{"org.nspasteboard.ConcealedType", "org.nspasteboard.TransientType", "com.agilebits.onepassword"} {
		testCopy(p, "public.utf8-plain-text", []byte("hunter2"), flag, []byte{})
		if c, _, ok := p.read(0); !ok || !c.Marked || c.Text != "hunter2" {
			t.Errorf("a copy flagged %s: %+v, ok %v", flag, c, ok)
		}
	}
	// A program that names itself is the copy's program; no other copy has one.
	testCopy(p, "public.utf8-plain-text", []byte("named"), "org.nspasteboard.source", []byte("com.apple.Safari"))
	if c, _, ok := p.read(0); !ok || c.App != "safari" {
		t.Errorf("a copy that names its program: %+v, ok %v", c, ok)
	}
	// A picture.
	testCopy(p, "public.png", picture)
	if c, _, ok := p.read(0); !ok || !bytes.Equal(c.PNG, picture) || c.Width != 5 || c.Height != 3 {
		t.Errorf("a picture: %d bytes, %d×%d, ok %v", len(c.PNG), c.Width, c.Height, ok)
	}
	// A text over the limit is not taken, and neither are its other forms;
	// a form over its own limit is left out.
	long := bytes.Repeat([]byte("x"), 200)
	testCopy(p, "public.utf8-plain-text", long, "public.html", []byte("<p>x</p>"))
	if c, _, ok := p.read(100); !ok || !c.TooLong || c.Text != "" || c.HTML != nil {
		t.Errorf("a text over the limit: %+v, ok %v", c, ok)
	}
	testCopy(p, "public.utf8-plain-text", []byte("short"), "public.html", bytes.Repeat([]byte("h"), RichLimit(100)+1))
	if c, _, ok := p.read(100); !ok || c.Text != "short" || c.HTML != nil || len(c.LeftOut) != 1 || c.LeftOut[0] != "HTML" {
		t.Errorf("a text with HTML over the limit: text %q, %d bytes of HTML, left out %v, ok %v", c.Text, len(c.HTML), c.LeftOut, ok)
	}
	// Blank text is no copy, and neither is an empty pasteboard.
	testCopy(p, "public.utf8-plain-text", []byte("  \n"))
	if c, _, ok := p.read(0); ok {
		t.Errorf("blanks were a copy: %+v", c)
	}
}

func TestWhatNclipPutsOnTheClipboard(t *testing.T) {
	p := scratchBoard(t)
	has := func(kind string) bool { _, ok := testData(p, kind); return ok }
	data := func(kind string) string { b, _ := testData(p, kind); return string(b) }
	if _, err := p.write(Clip{Text: "plain", HTML: htmlFormat([]byte("<i>plain</i>")), RTF: []byte(`{\rtf1 plain}`)}, Mark{1}); err != nil {
		t.Fatal(err)
	}
	if !has("public.utf8-plain-text") || !has("public.html") || !has("public.rtf") || !has("net.sn-s.nclip") || has("org.nspasteboard.ConcealedType") {
		t.Error("a text with its forms is not on the pasteboard as it should be")
	}
	if got := data("public.html"); got != "<i>plain</i>" {
		t.Errorf("the HTML went out as %q", got)
	}
	// A private one is flagged for the other clipboard histories.
	if _, err := p.write(Clip{Text: "a secret", Private: true}, Mark{2}); err != nil {
		t.Fatal(err)
	}
	if !has("org.nspasteboard.ConcealedType") || !has("net.sn-s.nclip") {
		t.Error("a private text is not flagged")
	}
	// Files go as files, and as their paths for programs that take text.
	if _, err := p.write(Clip{Files: []string{"/tmp/a b.txt", "/tmp/c.txt"}}, Mark{3}); err != nil {
		t.Fatal(err)
	}
	if !has("public.file-url") || data("public.utf8-plain-text") != "/tmp/a b.txt\n/tmp/c.txt" {
		t.Errorf("files: as text %q", data("public.utf8-plain-text"))
	}
}

func TestKeyNamesOfAMac(t *testing.T) {
	// Every key a hotkey may have, a Mac's keyboard has, but the function
	// keys beyond F20.
	for _, name := range []string{"A", "Z", "0", "9", "`", "SPACE", "F1", "F12", "F20"} {
		if _, ok := keyCodes[name]; !ok {
			t.Errorf("no key code for %s", name)
		}
	}
	if _, ok := keyCodes["F21"]; ok {
		t.Error("a Mac has no F21")
	}
	if got := HotkeyName(Hotkey{Ctrl: true, Alt: true, Win: true, Key: "V"}); got != "Ctrl+Option+Cmd+V" {
		t.Errorf("a hotkey is worded %q", got)
	}
}

func TestLaunchAgent(t *testing.T) {
	file := agent("/Users/a&b/bin/nclipd", true)
	if !strings.Contains(file, "<string>/Users/a&amp;b/bin/nclipd</string>") || !atLogin.MatchString(file) {
		t.Errorf("an agent that starts at login:\n%s", file)
	}
	if atLogin.MatchString(agent("/x/nclipd", false)) {
		t.Error("an agent that does not start at login reads as one that does")
	}
}
