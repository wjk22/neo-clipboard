package ui

import (
	"image"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// extra is what the preview shows with its text, once the translation is
// there: the label with the way, then the translation's lines; or the note.
func (d *desk) extra() []string {
	d.t.Helper()
	for range 500 {
		d.frame()
		s := &d.u.text
		if !s.has {
			return nil
		}
		lines := []string{s.label}
		for _, l := range s.extra {
			lines = append(lines, spanText(l))
		}
		if !s.noted || !strings.HasPrefix(lines[1], "Translating") {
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
	if got := d.extra(); len(got) != 2 || got[0] != "en → pl  ·  Ctrl+Tab the other way" || got[1] != "[pl] Good morning" || d.u.text.sides {
		t.Errorf("the preview's translation: %q", got)
	}
	d.press(key.NameTab, key.ModCtrl)
	if got := d.extra(); len(got) != 2 || !strings.HasPrefix(got[0], "pl → en") || got[1] != "[en] Good morning" {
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

// A text beside its translation: the preview asks for room for two sides,
// each as wide as a side wants, and a long paragraph wraps in both, line
// beside line.
func TestTheTwoSidesOfAText(t *testing.T) {
	d := newDesk(t)
	d.m.Translator = func(how, text string) (string, popup.Way, error) {
		return strings.ToUpper(text), popup.Way{From: "pl", To: "en"}, nil
	}
	long := strings.Repeat("Długie zdanie, które się ciągnie i ciągnie. ", 60)
	d.add(store.New{Content: long + "\nA second paragraph."}) // 1
	d.add(store.New{Content: "hotel"})                        // 2
	d.open()
	d.u.PanelMax = image.Pt(2400, 900)
	d.press(key.NameRightArrow, 0)
	d.frame()
	alone := d.u.PanelWant

	// Stacked, as out of the box: the translation under the text.
	d.m.Pair = "en:pl"
	d.extra()
	d.frame()
	stacked := d.u.PanelWant
	if d.u.text.sides || stacked.X != alone.X || stacked.Y <= alone.Y {
		t.Errorf("hotel with its translation under it wants %v, alone %v", stacked, alone)
	}
	// Side by side, as the settings may say.
	d.m.Beside = true
	d.extra()
	d.frame()
	short := d.u.PanelWant
	if !d.u.text.sides {
		t.Fatal("the preview is not side by side")
	}
	if short.X < alone.X || short.X > 2*alone.X {
		t.Errorf("hotel beside its translation wants %v, alone %v", short, alone)
	}

	d.press(key.NameDownArrow, 0)
	got := d.extra()
	if len(got) != 3 || got[0] != "pl → en  ·  Ctrl+Tab the other way" || got[1] != strings.ToUpper(long) || got[2] != "A SECOND PARAGRAPH." {
		t.Fatalf("the long text's translation: %d lines", len(got))
	}
	d.frame()
	both := d.u.PanelWant
	if both.X < 2*880 || both.X > 2*880+24+120 || both.Y < 400 || both.Y > 900 {
		t.Errorf("a long text beside its translation wants %v", both)
	}
	// Given that window, each side wraps the paragraph into many rows of
	// its own width, and the second paragraph is beside the second.
	d.beside.size = both
	d.frame()
	d.frame()
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(both)}
	e, _ := d.m.Current()
	side := (both.X - 2*8 - 24) / 2
	row := d.u.besides(gtx, e, &d.u.text, 1, side, 24, 10)
	if row.Size.Y < 10*20 || row.Size.X > 2*side+24 {
		t.Errorf("the first paragraph beside its translation is %v, in sides of %d", row.Size, side)
	}
}

// The label names the way; Ctrl+Tab only where there is another way to go.
func TestTheLabelOfOneLanguage(t *testing.T) {
	if label, _, _ := translation(popup.Shown{Way: "pl → en", Text: "x"}); label != "pl → en" {
		t.Errorf("into one language: %q", label)
	}
	if label, _, _ := translation(popup.Shown{Way: "pl → en", Text: "x", Flips: true}); label != "pl → en  ·  Ctrl+Tab the other way" {
		t.Errorf("between two: %q", label)
	}
	if label, lines, noted := translation(popup.Shown{Note: "already en"}); label != "" || !noted || lines[0][0].Text != "already en" {
		t.Errorf("already in it: %q %v %v", label, lines, noted)
	}
}

// The Ctrl+Tab hint follows the mode: a Polish text goes pl → en in both,
// and only the pair has another way to go.
func TestTheHintFollowsTheMode(t *testing.T) {
	d := newDesk(t)
	d.m.Translator = func(how, text string) (string, popup.Way, error) {
		return "[en] " + text, popup.Way{From: "pl", To: "en"}, nil
	}
	d.add(store.New{Content: "Dzień dobry"})
	d.open()
	for _, c := range []struct{ mode, label string }{
		{"en-pl", "pl → en  ·  Ctrl+Tab the other way"},
		{"en", "pl → en"},
		{"en-pl", "pl → en  ·  Ctrl+Tab the other way"},
	} {
		d.typ("/nuts " + c.mode)
		d.press(key.NameReturn, 0)
		if !d.u.text.has {
			d.press(key.NameRightArrow, 0)
		}
		if got := d.extra(); len(got) != 2 || got[0] != c.label || got[1] != "[en] Dzień dobry" {
			t.Errorf("/nuts %s: %q", c.mode, got)
		}
	}
}
