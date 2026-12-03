package platform

import (
	"bytes"
	"fmt"
	"strconv"
)

// A text's HTML is kept in the history in one form on every system: the
// "HTML Format" of Windows' clipboard, a few lines that say where the HTML
// and the copied piece of it begin and end, and then the HTML. A history
// moves between the systems, and an entry copied on one is pasted on the
// other. On Linux the clipboard has the bare HTML, as text/html: htmlFormat
// makes the one of the other when it is copied, and htmlPlain when it is
// pasted.

const (
	htmlHead   = "Version:0.9\r\nStartHTML:%010d\r\nEndHTML:%010d\r\nStartFragment:%010d\r\nEndFragment:%010d\r\n"
	htmlBefore = "<html><body>\r\n<!--StartFragment-->"
	htmlAfter  = "<!--EndFragment-->\r\n</body></html>"
)

// htmlFormat is a piece of HTML as "HTML Format".
func htmlFormat(html []byte) []byte {
	head := len(fmt.Sprintf(htmlHead, 0, 0, 0, 0))
	from := head + len(htmlBefore)
	to := from + len(html)
	out := fmt.Appendf(nil, htmlHead, head, to+len(htmlAfter), from, to)
	return append(append(append(out, htmlBefore...), html...), htmlAfter...)
}

// htmlPlain is the HTML of an "HTML Format": the piece alone where
// htmlFormat made it, and so what was copied, byte for byte; otherwise the
// whole of it, since a piece of a table from Excel is rows without their
// table. It says that it is UTF-8, which "HTML Format" always is and which
// a program on Linux has to be told.
func htmlPlain(format []byte) []byte {
	at := func(name string) int {
		i := bytes.Index(format, []byte(name+":"))
		if i < 0 || i > 400 {
			return -1
		}
		rest := format[i+len(name)+1:]
		end := bytes.IndexAny(rest, "\r\n")
		if end < 0 {
			return -1
		}
		n, err := strconv.Atoi(string(bytes.TrimSpace(rest[:end])))
		if err != nil || n > len(format) {
			return -1
		}
		return n
	}
	html := format
	if from, to := at("StartHTML"), at("EndHTML"); from >= 0 && to >= from {
		html = format[from:to]
	} else if i := bytes.IndexByte(format, '<'); i >= 0 && bytes.HasPrefix(format, []byte("Version:")) {
		html = format[i:]
	}
	if bytes.HasPrefix(html, []byte(htmlBefore)) && bytes.HasSuffix(html, []byte(htmlAfter)) {
		return html[len(htmlBefore) : len(html)-len(htmlAfter)]
	}
	if bytes.Contains(bytes.ToLower(html[:min(len(html), 1024)]), []byte("charset=")) {
		return html
	}
	return append([]byte(`<meta http-equiv="content-type" content="text/html; charset=utf-8">`), html...)
}
