//go:build windows && live

package platform

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A test on a real desktop writes to the clipboard, and the clipboard is
// someone's. What it holds is kept first, all of it, and put back at the
// end. If it can't be kept whole, the test does not start.

var (
	pEnumClipboardFormats    = user32.NewProc("EnumClipboardFormats")
	pCountClipboardFormats   = user32.NewProc("CountClipboardFormats")
	pGetClipboardFormatNameW = user32.NewProc("GetClipboardFormatNameW")
)

const (
	cfBitmap  = 2
	cfPalette = 9
	cfDIBV5   = 17
)

// kept is everything a clipboard held: each form with its bytes, in the
// clipboard's order. It is in memory only: what was copied goes into no file.
type kept []form

// inMemory are the standard forms whose content is bytes in memory, which
// can be read and written back: the texts, the bitmaps with their header,
// lists of files, and a few older ones. Every form a program registered by
// a name (from 0xC000) is such bytes too.
var inMemory = []uintptr{1 /* CF_TEXT */, 4 /* CF_SYLK */, 5 /* CF_DIF */, 6 /* CF_TIFF */, 7, /* CF_OEMTEXT */
	cfDIB, 10 /* CF_PENDATA */, 11 /* CF_RIFF */, 12 /* CF_WAVE */, cfUnicodeText, cfHDrop, 16 /* CF_LOCALE */, cfDIBV5}

// keep reads everything that is on the clipboard. It fails if something is
// there that it can't read or could not put back: a drawing as Windows
// keeps it (a metafile), or a form a program draws itself.
func keep() (kept, error) {
	if err := openClipboard(0); err != nil {
		return nil, err
	}
	defer pCloseClipboard.Call()
	var all []uintptr
	for f, _, _ := pEnumClipboardFormats.Call(0); f != 0; f, _, _ = pEnumClipboardFormats.Call(f) {
		all = append(all, f)
	}
	if n, _, _ := pCountClipboardFormats.Call(); int(n) != len(all) {
		return nil, fmt.Errorf("the clipboard has %d forms, and %d could be listed", n, len(all))
	}
	k := kept{}
	for _, f := range all {
		switch {
		case (f == cfBitmap || f == cfPalette) && (slices.Contains(all, cfDIB) || slices.Contains(all, cfDIBV5)):
			continue // Windows makes these of the bitmap that is kept
		case f < 0xC000 && !slices.Contains(inMemory, f):
			return nil, fmt.Errorf("the clipboard holds the form %s, which can't be put back", formatName(f))
		}
		b := data(f)
		if b == nil {
			return nil, fmt.Errorf("the clipboard's form %s could not be read", formatName(f))
		}
		k = append(k, form{f, b})
	}
	return k, nil
}

// formatName names a form of the clipboard, for a message.
func formatName(f uintptr) string {
	buf := make([]uint16, 128)
	if n, _, _ := pGetClipboardFormatNameW.Call(f, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 {
		return fmt.Sprintf("%q", windows.UTF16ToString(buf))
	}
	return fmt.Sprintf("number %d", f)
}

// putBack makes the clipboard hold again what was kept, and looks whether it
// does.
func (k kept) putBack() error {
	if err := openClipboard(0); err != nil {
		return err
	}
	ok, _, err := pEmptyClipboard.Call()
	if ok != 0 {
		err = publish(k, func(f form) error {
			h, err := global(f.bytes)
			if err != nil {
				return err
			}
			if ok, _, err := pSetClipboardData.Call(f.format, h); ok == 0 {
				pGlobalFree.Call(h)
				return err
			}
			return nil
		}, func() {})
	}
	pCloseClipboard.Call()
	if err != nil {
		return err
	}
	now, err := keep()
	if err != nil {
		return err
	}
	for _, was := range k {
		i := slices.IndexFunc(now, func(f form) bool { return f.format == was.format })
		// Windows may hand out more bytes than were put in, never fewer.
		if i < 0 || !bytes.HasPrefix(now[i].bytes, was.bytes) {
			return fmt.Errorf("the form %s is not on the clipboard as it was", formatName(was.format))
		}
	}
	return nil
}

// size is how many bytes were kept.
func (k kept) size() (n int) {
	for _, f := range k {
		n += len(f.bytes)
	}
	return n
}

// TestLiveKeep keeps what the clipboard holds while something else is tried
// on this desktop, by hand or by a script, and puts it back afterwards:
//
//	set NCLIP_KEEP=C:\Temp\nclip-try\kept
//	platform-live.test.exe -test.run TestLiveKeep -test.v -test.timeout 0
//
// It makes the file NCLIP_KEEP names, empty, once everything is kept: only
// then may the clipboard be written to. When that file is removed, it puts
// everything back and ends. Without the name it does nothing.
func TestLiveKeep(t *testing.T) {
	flag := os.Getenv("NCLIP_KEEP")
	if flag == "" {
		t.Skip("NCLIP_KEEP names no file")
	}
	held, err := keep()
	if err != nil {
		t.Fatal("nothing is kept, so leave the clipboard alone: ", err)
	}
	if err := os.WriteFile(flag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("kept %d forms, %d bytes; they are put back when %s is removed", len(held), held.size(), flag)
	for {
		if _, err := os.Stat(flag); os.IsNotExist(err) {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := held.putBack(); err != nil {
		t.Fatal("the clipboard does not hold again what it held: ", err)
	}
	t.Logf("put back %d forms", len(held))
}
