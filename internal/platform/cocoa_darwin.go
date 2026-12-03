//go:build darwin && cgo

package platform

/*
#cgo CFLAGS: -fobjc-arc -Wno-deprecated-declarations
#cgo LDFLAGS: -framework Cocoa -framework Carbon -framework Vision -framework ApplicationServices

#include "cocoa_darwin.h"
*/
import "C"

import (
	"errors"
	"strings"
	"time"
	"unsafe"
)

// pasteboard is a pasteboard of macOS: the clipboard, or, for the tests, one
// with a name that nothing else knows.
type pasteboard struct {
	name *C.char // nil for the clipboard
}

// count is the pasteboard's change count: it goes up with everything that
// is put there.
func (p pasteboard) count() int { return int(C.nclipCount(p.name)) }

// read takes a copy off the pasteboard. ok is false if there is nothing on
// it that nclip records, the pasteboard did not answer, or something else
// was copied while it was read. count is the change count the reading began
// at.
func (p pasteboard) read(maxText int) (c Copy, count int, ok bool) {
	c.At = time.Now()
	var got C.nclipCopy
	C.nclipRead(p.name, C.long(maxText), C.long(RichLimit(maxText)), &got)
	defer C.nclipFree(&got)
	count = int(got.count)
	switch {
	case got.failed != 0 || got.moved != 0:
		return c, count, false
	case got.own != 0:
		c.Own = true
		return c, count, true
	}
	// Whether a copy is marked is told by the names of what it comes in,
	// not by reading any of it: there is no reading of a mark that can fail.
	c.Marked = got.marked != 0
	if got.source != nil {
		c.App = bundleName(C.GoString(got.source))
	}
	switch {
	case got.files != nil:
		c.Files = strings.Split(C.GoString(got.files), "\n")
	case got.tooLong != 0:
		c.TooLong = true
	case got.text != nil:
		c.Text = C.GoString(got.text)
		if got.html != nil {
			c.HTML = htmlFormat(C.GoBytes(got.html, C.int(got.htmlLen)))
		}
		if got.rtf != nil {
			c.RTF = C.GoBytes(got.rtf, C.int(got.rtfLen))
		}
		if got.leftHTML != 0 {
			c.LeftOut = append(c.LeftOut, "HTML")
		}
		if got.leftRTF != 0 {
			c.LeftOut = append(c.LeftOut, "RTF")
		}
	case got.png != nil:
		file := C.GoBytes(got.png, C.int(got.pngLen))
		w, h, err := pngSize(file)
		if err != nil {
			return c, count, false
		}
		c.PNG, c.Width, c.Height = file, w, h
	default:
		return c, count, false
	}
	return c, count, true
}

// write makes a Clip the pasteboard's content, with a mark, and returns the
// change count the pasteboard has with it.
func (p pasteboard) write(c Clip, mark Mark) (int, error) {
	var text, files *C.char
	var html, rtf, png unsafe.Pointer
	var htmlLen, rtfLen, pngLen int
	switch {
	case len(c.Files) > 0:
		files = C.CString(strings.Join(c.Files, "\n"))
		defer C.free(unsafe.Pointer(files))
	case c.PNG != nil:
		png, pngLen = C.CBytes(c.PNG), len(c.PNG)
		defer C.free(png)
	default:
		text = C.CString(strings.ReplaceAll(c.Text, "\x00", ""))
		defer C.free(unsafe.Pointer(text))
		if plain := htmlPlain(c.HTML); len(plain) > 0 {
			html, htmlLen = C.CBytes(plain), len(plain)
			defer C.free(html)
		}
		if len(c.RTF) > 0 {
			rtf, rtfLen = C.CBytes(c.RTF), len(c.RTF)
			defer C.free(rtf)
		}
	}
	private := 0
	if c.Private {
		private = 1
	}
	count := C.nclipWrite(p.name, unsafe.Pointer(&mark[0]), C.int(len(mark)), C.int(private),
		text, html, C.long(htmlLen), rtf, C.long(rtfLen), files, png, C.long(pngLen))
	if count < 0 {
		return 0, errors.New("macOS did not take it onto the clipboard")
	}
	return int(count), nil
}

// mine reports whether the pasteboard is still nclip's write with a mark:
// nil if it is.
func (p pasteboard) mine(mark Mark) error {
	if C.nclipMine(p.name, unsafe.Pointer(&mark[0]), C.int(len(mark))) == 0 {
		return errChanged
	}
	return nil
}

// bundleName is the name a program has in #app: tags, from the name it has
// for macOS: "com.apple.Safari" is "safari".
func bundleName(id string) string {
	return appName(id[strings.LastIndex(id, ".")+1:])
}

// ReadText reads what is written in a picture, with the Vision framework of
// macOS, on this computer: nothing of the picture leaves it.
func ReadText(file []byte) (string, error) {
	if len(file) == 0 {
		return "", errors.New("there is no picture to read")
	}
	var why *C.char
	text := C.nclipReadText(unsafe.Pointer(&file[0]), C.long(len(file)), &why)
	if text == nil {
		defer C.free(unsafe.Pointer(why))
		return "", errors.New("macOS could not read the picture: " + C.GoString(why))
	}
	defer C.free(unsafe.Pointer(text))
	var lines []string
	for _, line := range strings.Split(C.GoString(text), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n"), nil
}

// release gives up a pasteboard with a name, which the tests make.
func (p pasteboard) release() {
	C.nclipRelease(p.name)
	C.free(unsafe.Pointer(p.name))
}

// What follows is for the tests, which can't speak to macOS themselves.

// named is a pasteboard with a name.
func named(name string) pasteboard { return pasteboard{name: C.CString(name)} }

// testCopy puts forms on a pasteboard as any program would: a kind and its
// bytes, and so on.
func testCopy(p pasteboard, forms ...any) bool {
	for i := 0; i+1 < len(forms); i += 2 {
		kind, data := C.CString(forms[i].(string)), forms[i+1].([]byte)
		bytes := C.CBytes(data)
		C.nclipPutAdd(kind, bytes, C.long(len(data)))
		C.free(bytes)
		C.free(unsafe.Pointer(kind))
	}
	return C.nclipPutEnd(p.name) != 0
}

// testData is what a pasteboard has in a kind, and whether it has that kind.
func testData(p pasteboard, kind string) ([]byte, bool) {
	name := C.CString(kind)
	defer C.free(unsafe.Pointer(name))
	var n C.long
	data := C.nclipData(p.name, name, &n)
	if n < 0 {
		return nil, false
	}
	defer C.free(data)
	return C.GoBytes(data, C.int(n)), true
}
