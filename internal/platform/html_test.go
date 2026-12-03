package platform

import (
	"bytes"
	"strings"
	"testing"
)

func TestHTMLBetweenTheSystems(t *testing.T) {
	// What is copied on Linux comes back as it was.
	for _, piece := range []string{"<b>bold</b>", "", "<meta charset=utf-8><table><tr><td>ä</td></tr></table>", "<html><body>whole</body></html>"} {
		format := htmlFormat([]byte(piece))
		if got := string(htmlPlain(format)); got != piece {
			t.Errorf("%q came back as %q", piece, got)
		}
		// And is an "HTML Format" as Windows reads it: the numbers say where
		// the piece is.
		text := string(format)
		var from, to int
		for _, line := range strings.Split(text, "\r\n") {
			if rest, ok := strings.CutPrefix(line, "StartFragment:"); ok {
				from = number(t, rest)
			}
			if rest, ok := strings.CutPrefix(line, "EndFragment:"); ok {
				to = number(t, rest)
			}
		}
		if text[from:to] != piece {
			t.Errorf("the fragment of %q is %q", piece, text[from:to])
		}
	}
	// What Excel copied on Windows goes whole, and says that it is UTF-8.
	excel := "<html><head><style>td{color:red}</style></head><body><table><!--StartFragment--><tr><td>1</td></tr><!--EndFragment--></table></body></html>"
	head := "Version:1.0\r\nStartHTML:%s\r\nEndHTML:%s\r\nStartFragment:0000000000\r\nEndFragment:0000000000\r\n"
	start := len(head) - 4 + 20
	format := []byte(strings.NewReplacer("StartHTML:%s", "StartHTML:"+pad(start), "EndHTML:%s", "EndHTML:"+pad(start+len(excel))).Replace(head) + excel)
	got := htmlPlain(format)
	if !bytes.HasSuffix(got, []byte(excel)) || !bytes.HasPrefix(got, []byte("<meta ")) {
		t.Errorf("Excel's piece became %q", got)
	}
	// Something that is no "HTML Format" stays as it is.
	if got := string(htmlPlain([]byte("<p>charset=utf-8</p>"))); got != "<p>charset=utf-8</p>" {
		t.Errorf("bare HTML became %q", got)
	}
}

func pad(n int) string { return strings.Repeat("0", 10-len(itoa(n))) + itoa(n) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

func number(t *testing.T, s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			t.Fatalf("%q is no number", s)
		}
		n = n*10 + int(c-'0')
	}
	return n
}
