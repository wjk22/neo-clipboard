package platform

import (
	"testing"
)

// nclip's marker and what keeps a private copy out of other histories are on
// the clipboard before the content is.
func TestClipFormsContentLast(t *testing.T) {
	for name, c := range map[string]Clip{
		"text":    {Text: "the recovery words", Private: true},
		"files":   {Files: []string{`C:\\a.txt`}, Private: true},
		"picture": {PNG: []byte("not a picture"), Private: true},
		"table":   {Text: "a\tb", HTML: []byte("<table>"), RTF: []byte(`{\rtf1}`), Private: true},
	} {
		forms := clipForms(c, Mark{7})
		want := []uintptr{fmtOwn(), fmtExclude(), fmtCanInclude(), fmtCanUpload(), fmtViewerIgnore()}
		if len(forms) <= len(want) {
			t.Fatalf("%s: %d forms", name, len(forms))
		}
		for i, f := range want {
			if f == 0 || forms[i].format != f {
				t.Errorf("%s: form %d is format %d, not %d", name, i, forms[i].format, f)
			}
		}
		for _, f := range forms[len(want):] {
			if f.format != cfUnicodeText && f.format != cfHDrop && f.format != fmtPNG() && f.format != cfDIB && f.format != fmtHTML() && f.format != fmtRTF() {
				t.Errorf("%s: format %d after the markers", name, f.format)
			}
		}
	}
	// What is not private carries the marker alone, first.
	if forms := clipForms(Clip{Text: "plain"}, Mark{7}); len(forms) != 2 || forms[0].format != fmtOwn() || forms[1].format != cfUnicodeText {
		t.Errorf("plain text: %v", forms)
	}
}

// A text that was copied with its HTML and RTF goes back with them: those
// first, each as it was and with a zero at its end, the plain text last.
func TestClipFormsOfARichCopy(t *testing.T) {
	html, rtf := []byte("Version:0.9 <table>"), []byte(`{\rtf1 a\cell b}`)
	forms := clipForms(Clip{Text: "a\tb", HTML: html, RTF: rtf}, Mark{7})
	if len(forms) != 4 || forms[0].format != fmtOwn() || forms[1].format != fmtHTML() || forms[2].format != fmtRTF() || forms[3].format != cfUnicodeText {
		t.Fatalf("forms: %v", forms)
	}
	if string(forms[1].bytes) != string(html)+"\x00" || string(forms[2].bytes) != string(rtf)+"\x00" {
		t.Errorf("HTML %q, RTF %q", forms[1].bytes, forms[2].bytes)
	}
	if len(html) != 19 {
		t.Errorf("the entry's own HTML was written to: %q", html)
	}
	// One of the two alone, and none of them for files or a picture.
	if forms := clipForms(Clip{Text: "a", RTF: rtf}, Mark{7}); len(forms) != 3 || forms[1].format != fmtRTF() {
		t.Errorf("RTF alone: %v", forms)
	}
	if forms := clipForms(Clip{PNG: []byte("x"), HTML: html}, Mark{7}); len(forms) != 2 && len(forms) != 3 || forms[1].format != fmtPNG() {
		t.Errorf("a picture with HTML: %v", forms)
	}
}
