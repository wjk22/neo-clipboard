package ui

import (
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// extra is what the preview shows under its text, line by line, once the
// translation is there.
func (d *desk) extra() []string {
	d.t.Helper()
	for range 500 {
		d.frame()
		var lines []string
		for _, l := range d.u.text.extra {
			lines = append(lines, spanText(l))
		}
		if len(lines) < 2 || !strings.HasPrefix(lines[1], "Translating") {
			return lines
		}
		time.Sleep(2 * time.Millisecond)
	}
	d.t.Fatal("the translation never came")
	return nil
}

func TestNutsInThePopup(t *testing.T) {
	d := newDesk(t)
	var mu sync.Mutex
	var given []string
	asked := func() int { mu.Lock(); defer mu.Unlock(); return len(given) }
	d.m.Translator = func(how, text string) (string, popup.Way, error) {
		mu.Lock()
		given = append(given, how+"|"+text)
		mu.Unlock()
		if strings.Contains(how, "-") {
			from, to, _ := strings.Cut(how, "-")
			return "[" + to + "] " + text, popup.Way{From: from, To: to}, nil
		}
		return "[pl] " + text, popup.Way{From: "en", To: "pl"}, nil
	}
	d.add(store.New{Content: "Good morning"})
	d.open()

	d.typ("/nuts en-pl")
	if len(d.ids()) != 1 {
		t.Errorf("/nuts was searched for: %v", d.ids())
	}
	d.press(key.NameReturn, 0)
	if d.m.Pair != "en:pl" || d.u.search.Text() != "" || d.m.Query != "" || d.remembered != 1 || len(d.pasted) != 0 {
		t.Fatalf("Enter on /nuts en-pl: pair %q, field %q, remembered %d, pasted %v", d.m.Pair, d.u.search.Text(), d.remembered, d.pasted)
	}
	if asked() != 0 {
		t.Error("something was translated without a preview")
	}

	d.press(key.NameRightArrow, 0)
	if got := d.extra(); len(got) < 3 || got[1] != "en → pl      Ctrl+Tab the other way" || got[2] != "[pl] Good morning" {
		t.Errorf("the preview's translation: %q", got)
	}
	d.press(key.NameTab, key.ModCtrl)
	if got := d.extra(); len(got) < 3 || !strings.HasPrefix(got[1], "pl → en") || got[2] != "[en] Good morning" {
		t.Errorf("after Ctrl+Tab: %q", got)
	}
	if d.m.Columns {
		t.Error("Ctrl+Tab switched the view")
	}
	d.press(key.NameReturn, key.ModShift)
	if len(d.written) != 1 {
		t.Errorf("Shift+Enter asked for %v", d.written)
	}

	// Esc closes the preview and the popup, and leaves translation on.
	d.press(key.NameEscape, 0)
	d.press(key.NameEscape, 0)
	if d.hidden != 1 || d.m.Pair != "en:pl" {
		t.Errorf("Esc: hidden %d, pair %q", d.hidden, d.m.Pair)
	}
	d.open()
	d.typ("/nuts off")
	d.press(key.NameReturn, 0)
	if d.m.Pair != "" || d.u.search.Text() != "" {
		t.Errorf("/nuts off: pair %q, field %q", d.m.Pair, d.u.search.Text())
	}
	d.press(key.NameRightArrow, 0)
	if got := d.extra(); got != nil {
		t.Errorf("with translation off the preview shows %q", got)
	}
	if asked() != 2 {
		t.Errorf("nuts was asked %d times", asked())
	}
}
