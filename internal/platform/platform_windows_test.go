package platform

import "testing"

// nclip's marker and what keeps a private copy out of other histories are on
// the clipboard before the content is.
func TestClipFormsContentLast(t *testing.T) {
	for name, c := range map[string]Clip{
		"text":    {Text: "the recovery words", Private: true},
		"files":   {Files: []string{`C:\\a.txt`}, Private: true},
		"picture": {PNG: []byte("not a picture"), Private: true},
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
			if f.format != cfUnicodeText && f.format != cfHDrop && f.format != fmtPNG() && f.format != cfDIB {
				t.Errorf("%s: format %d after the markers", name, f.format)
			}
		}
	}
	// What is not private carries the marker alone, first.
	if forms := clipForms(Clip{Text: "plain"}, Mark{7}); len(forms) != 2 || forms[0].format != fmtOwn() || forms[1].format != cfUnicodeText {
		t.Errorf("plain text: %v", forms)
	}
}
