package popup

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// fakeNuts is nuts as the tests have it: Polish goes into English, anything
// else into Polish, and what it was given is noted, to see what never went
// to it.
type fakeNuts struct {
	mu    sync.Mutex
	given []string // "how|text"
	fail  error
	hold  chan struct{} // where it is not nil, nuts answers once it is closed
}

func (f *fakeNuts) translate(how, text string) (string, Way, error) {
	f.mu.Lock()
	f.given = append(f.given, how+"|"+text)
	fail := f.fail
	f.mu.Unlock()
	if f.hold != nil {
		<-f.hold
	}
	if fail != nil {
		return "", Way{}, fail
	}
	from, to := "en", "pl"
	switch {
	case !strings.ContainsAny(how, ":-"): // into one language; one already in it stays as it is
		from, to = "en", how
		if strings.ContainsAny(text, "ńś") {
			from = "pl"
		}
		if from == to {
			return text, Way{from, to}, nil
		}
	case strings.Contains(how, "-"):
		from, to, _ = strings.Cut(how, "-")
	case strings.ContainsAny(text, "ńś") || text == "hotel":
		from, to = "pl", "en"
	}
	return "[" + to + "] " + text, Way{from, to}, nil
}

func (f *fakeNuts) asked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.given)
}

// arrive waits until the selected entry's translation is no longer on its
// way, and gives it.
func arrive(t *testing.T, m *Model) Shown {
	t.Helper()
	e, _ := m.Current()
	for range 500 {
		if got, _ := m.Translation(e); !strings.HasPrefix(got.Note, "Translating") {
			return got
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("the translation never came")
	return Shown{}
}

func TestParsePair(t *testing.T) {
	for in, want := range map[string]string{
		"en-pl":       "en:pl",
		"de-pl":       "de:pl",
		"en:pt-br":    "en:pt-BR",
		"zh-hant:en":  "zh-Hant:en",
		"en-pt-br":    "",
		"en":          "en",
		"de":          "de",
		"english":     "",
		"en-en":       "",
		"english-pl":  "",
		"off-pl:x":    "",
		"e1-pl":       "",
		"":            "",
		"en:pl:de":    "",
		"pt-br:pt-pt": "pt-BR:pt-PT",
	} {
		got, err := ParsePair(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("ParsePair(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if got := ShowPair("en:pt-BR"); got != "en⇄pt-BR" {
		t.Errorf("shown as %q", got)
	}
	if got := ShowPair("en"); got != "→en" {
		t.Errorf("one language shown as %q", got)
	}
}

// /nuts en translates everything into one language. A text nuts finds in
// it already is shown as already in it, asked for once, and Shift+Enter
// pastes it as it is; Ctrl+Tab has no other way to go. It is a mode like a
// pair: either replaces the other, and the tray keeps the last.
func TestIntoOneLanguage(t *testing.T) {
	m, s := open(t)
	nuts := &fakeNuts{}
	m.Translator = nuts.translate
	english := add(t, s, store.New{Content: "Good morning"})
	polish := add(t, s, store.New{Content: "Dzień dobry"})
	m.Open(nil)

	m.SetQuery("/nuts en")
	if m.NutsHint() != "Enter translates everything into en" {
		t.Errorf("hint %q", m.NutsHint())
	}
	if !m.RunNuts() || m.Pair != "en" || m.Last != "en" || !m.Translating() || !strings.Contains(m.Done, "→en") {
		t.Fatalf("on: pair %q, last %q, done %q", m.Pair, m.Last, m.Done)
	}

	select1 := func(id int64) store.Entry {
		t.Helper()
		for i, e := range m.Entries {
			if e.ID == id {
				m.Selected = i
				return e
			}
		}
		t.Fatalf("entry %d is not listed", id)
		return store.Entry{}
	}
	e := select1(polish.ID)
	if got := arrive(t, m); got.Way != "pl → en" || got.Text != "[en] Dzień dobry" || got.Flips {
		t.Errorf("Polish: %+v", got)
	}
	if text, _, err := m.Other(e); err != nil || text != "[en] Dzień dobry" {
		t.Errorf("Shift+Enter on Polish: %q %v", text, err)
	}
	m.Flip()
	if got := arrive(t, m); got.Way != "pl → en" {
		t.Errorf("Ctrl+Tab turned it: %+v", got)
	}

	e = select1(english.ID)
	if got := arrive(t, m); got.Note != "already en" || got.Text != "" || got.Way != "" {
		t.Errorf("English: %+v", got)
	}
	if text, wait, err := m.Other(e); err != nil || wait != nil || text != "Good morning" {
		t.Errorf("Shift+Enter on English: %q %v", text, err)
	}
	m.Translation(e)
	m.Flip()
	if got := nuts.asked(); !slices.Equal(got, []string{"en|Dzień dobry", "en|Good morning"}) {
		t.Errorf("nuts was asked %q, want each once", got)
	}

	// A pair replaces it, and it a pair; the tray turns the last one on.
	m.SetQuery("/nuts en-pl")
	m.RunNuts()
	if m.Pair != "en:pl" || m.Last != "en:pl" {
		t.Errorf("/nuts en-pl after /nuts en: pair %q, last %q", m.Pair, m.Last)
	}
	m.SetQuery("/nuts en")
	m.RunNuts()
	if !m.SwitchTranslation() || m.Pair != "" || m.Last != "en" || !m.SwitchTranslation() || m.Pair != "en" {
		t.Errorf("the tray with /nuts en: pair %q, last %q", m.Pair, m.Last)
	}
}

// Without nuts there is no /nuts: it is searched for like any word, Enter
// on it is a paste, and the help says nothing of it.
func TestNoNutsNoTrace(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "Dzień dobry"})
	m.Open(nil)
	m.SetQuery("/nuts en-pl")
	if m.RunNuts() || m.Translating() || m.Pair != "" || m.NutsHint() != "" || len(m.Entries) != 0 {
		t.Errorf("without nuts /nuts did something: pair %q, hint %q, %d entries", m.Pair, m.NutsHint(), len(m.Entries))
	}
	m.Pair = "en:pl" // remembered from a computer that had it
	m.SetQuery("")
	e, _ := m.Current()
	if _, ok := m.Translation(e); ok || m.Translates(e) {
		t.Error("an entry has a translation without nuts")
	}
	m.Mode = Preview
	m.Flip()
	keys, search := m.Help()
	if !reflect.DeepEqual(keys, HelpKeys) || !reflect.DeepEqual(search, HelpSearch) {
		t.Error("the help changed without nuts")
	}
	for _, line := range append(keys, search...) {
		if strings.Contains(line[0]+line[1], "nuts") || strings.Contains(line[0], "Ctrl+Tab") {
			t.Errorf("the help names %q without nuts", line)
		}
	}
}

func TestNutsOnAndOff(t *testing.T) {
	m, s := open(t)
	nuts := &fakeNuts{}
	m.Translator = nuts.translate
	add(t, s, store.New{Content: "Good morning"})
	m.Open(nil)

	m.SetQuery("/nuts")
	if !strings.Contains(m.NutsHint(), "/nuts en-pl") || len(m.Entries) != 1 {
		t.Errorf("/nuts alone: hint %q, %d entries", m.NutsHint(), len(m.Entries))
	}
	m.SetQuery("/nuts en-p")
	if len(m.Entries) != 1 {
		t.Error("/nuts and its languages were searched for")
	}
	if m.RunNuts(); m.Pair != "" || m.Note == "" || m.Query != "/nuts en-p" {
		t.Errorf("a wrong pair: pair %q, note %q, query %q", m.Pair, m.Note, m.Query)
	}
	m.SetQuery("/nuts en-pl")
	if m.NutsHint() != "Enter translates en⇄pl" {
		t.Errorf("hint %q", m.NutsHint())
	}
	if !m.RunNuts() || m.Pair != "en:pl" || !m.Translating() || m.Query != "" || !strings.Contains(m.Done, "en⇄pl") {
		t.Fatalf("on: pair %q, query %q, done %q", m.Pair, m.Query, m.Done)
	}
	if len(nuts.asked()) != 0 {
		t.Error("turning it on translated something")
	}
	// Esc doesn't turn it off, nor does the popup going away.
	m.Mode = Preview
	m.Escape()
	m.Escape()
	m.Open(nil)
	if m.Pair != "en:pl" {
		t.Error("Esc or a new use of the popup turned translation off")
	}
	m.SetQuery("/nuts off")
	if m.NutsHint() != "Enter turns translation off" {
		t.Errorf("hint %q", m.NutsHint())
	}
	if !m.RunNuts() || m.Pair != "" || m.Translating() || m.Query != "" {
		t.Errorf("off: pair %q, query %q", m.Pair, m.Query)
	}
	m.SetQuery("good")
	if m.RunNuts() {
		t.Error("Enter on a search ran /nuts")
	}
}

// The tray's Translate line: off, and on again for the pair it was last on
// for; the same state as /nuts and /nuts off.
func TestTheTraySwitch(t *testing.T) {
	m, s := open(t)
	nuts := &fakeNuts{}
	m.Translator = nuts.translate
	add(t, s, store.New{Content: "Good morning"})
	m.Open(nil)
	if m.SwitchTranslation() || m.Pair != "" || m.Last != "" {
		t.Errorf("before a pair was set: pair %q, last %q", m.Pair, m.Last)
	}
	m.SetQuery("/nuts en-pl")
	m.RunNuts()
	if m.Pair != "en:pl" || m.Last != "en:pl" {
		t.Fatalf("/nuts en-pl: pair %q, last %q", m.Pair, m.Last)
	}
	if !m.SwitchTranslation() || m.Pair != "" || m.Translating() || m.Last != "en:pl" || m.Done != "Translation is off." {
		t.Errorf("off: pair %q, last %q, done %q", m.Pair, m.Last, m.Done)
	}
	if !m.SwitchTranslation() || m.Pair != "en:pl" || !m.Translating() || !strings.HasPrefix(m.Done, "Translation is on, en⇄pl") {
		t.Errorf("on again: pair %q, done %q", m.Pair, m.Done)
	}
	m.SetQuery("/nuts off")
	m.RunNuts()
	if m.Pair != "" || m.Last != "en:pl" {
		t.Errorf("/nuts off: pair %q, last %q", m.Pair, m.Last)
	}
	m.SetQuery("/nuts de-pl")
	m.RunNuts()
	if !m.SwitchTranslation() || !m.SwitchTranslation() || m.Pair != "de:pl" || m.Last != "de:pl" {
		t.Errorf("a new pair: pair %q, last %q", m.Pair, m.Last)
	}
	if len(nuts.asked()) != 0 {
		t.Errorf("switching translated %q", nuts.asked())
	}
}

func TestTheSelectedTextIsTranslated(t *testing.T) {
	m, s := open(t)
	nuts := &fakeNuts{}
	m.Translator, m.Pair = nuts.translate, "en:pl"
	arrived := make(chan struct{}, 10)
	m.Arrived = func() { arrived <- struct{}{} }
	add(t, s, store.New{Content: "Good morning"})                                      // 1
	add(t, s, store.New{Content: "Dzień dobry"})                                       // 2
	add(t, s, store.New{Content: "a password", Secret: true})                          // 3
	add(t, s, store.New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"})     // 4
	add(t, s, store.New{Content: "https://example.com/"})                              // 5
	add(t, s, store.New{Kind: store.Picture, PNG: []byte("png"), Width: 2, Height: 2}) // 6
	add(t, s, store.New{Kind: store.File, Content: "C:\\a.txt"})                       // 7
	tagged := add(t, s, store.New{Content: "my pin"})                                  // 8
	if _, err := s.Retag(tagged.ID, []string{store.SecretTag}, nil); err != nil {
		t.Fatal(err)
	}
	m.Open(nil)
	m.Mode = Preview

	// What is asked for is translated, once: the preview asks for the
	// selected entry alone.
	m.Select(slices.IndexFunc(m.Entries, func(e store.Entry) bool { return e.ID == 2 }))
	if got := arrive(t, m); got.Way != "pl → en" || got.Text != "[en] Dzień dobry" {
		t.Errorf("Polish: %+v", got)
	}
	m.Select(slices.IndexFunc(m.Entries, func(e store.Entry) bool { return e.ID == 1 }))
	if got := arrive(t, m); got.Way != "en → pl" || got.Text != "[pl] Good morning" {
		t.Errorf("English: %+v", got)
	}
	m.Translation(m.Entries[m.Selected])
	if got := nuts.asked(); !reflect.DeepEqual(got, []string{"en:pl|Dzień dobry", "en:pl|Good morning"}) {
		t.Errorf("nuts was given %q", got)
	}
	select {
	case <-arrived:
	default:
		t.Error("the popup was not told that a translation came")
	}

	// A secret is never given to nuts, a picture, files and a link have no
	// translation.
	for _, e := range m.Entries {
		got, ok := m.Translation(e)
		switch e.ID {
		case 3, 4, 8:
			if !ok || got.Note != "A secret is not translated." || got.Text != "" {
				t.Errorf("secret %d: %+v", e.ID, got)
			}
			if _, wait, err := m.Other(e); wait != nil || !errors.As(err, new(TranslateError)) {
				t.Errorf("Shift+Enter on secret %d: %v", e.ID, err)
			}
		case 5, 6, 7:
			if ok || m.Translates(e) {
				t.Errorf("entry %d of type %s has a translation", e.ID, e.Kind)
			}
		}
	}
	for _, id := range []int64{3, 4, 8} {
		m.Select(slices.IndexFunc(m.Entries, func(e store.Entry) bool { return e.ID == id }))
		m.Command('V') // shown for real it is still a secret
		m.Flip()
		m.Translation(m.Entries[m.Selected])
	}
	for _, given := range nuts.asked() {
		if strings.Contains(given, "password") || strings.Contains(given, "ghp_") || strings.Contains(given, "my pin") {
			t.Errorf("a secret went to nuts: %q", given)
		}
	}
	if n := len(nuts.asked()); n != 2 {
		t.Errorf("nuts was asked %d times", n)
	}

	// Shift+Enter: the translation, the way it is shown.
	m.Select(slices.IndexFunc(m.Entries, func(e store.Entry) bool { return e.ID == 2 }))
	if text, wait, err := m.Other(m.Entries[m.Selected]); text != "[en] Dzień dobry" || wait != nil || err != nil {
		t.Errorf("Shift+Enter: %q, %v", text, err)
	}

	// Another pair: what was translated before is translated anew.
	m.Pair = "de:pl"
	m.Translation(m.Entries[m.Selected])
	arrive(t, m)
	if got := nuts.asked(); got[len(got)-1] != "de:pl|Dzień dobry" {
		t.Errorf("after another pair nuts was given %q", got[len(got)-1])
	}
}

func TestCtrlTabFlips(t *testing.T) {
	m, s := open(t)
	nuts := &fakeNuts{}
	m.Translator, m.Pair = nuts.translate, "en:pl"
	add(t, s, store.New{Content: "hotel"}) // the same word in both: nuts takes it for Polish
	m.Open(nil)
	m.Mode = Preview
	m.Translation(m.Entries[0])
	if got := arrive(t, m); got.Way != "pl → en" {
		t.Fatalf("guessed %+v", got)
	}
	m.Flip()
	if got := arrive(t, m); got.Way != "en → pl" || got.Text != "[pl] hotel" {
		t.Errorf("flipped: %+v", got)
	}
	if text, _, _ := m.Other(m.Entries[0]); text != "[pl] hotel" {
		t.Errorf("Shift+Enter after Ctrl+Tab: %q", text)
	}
	m.Flip()
	if got := arrive(t, m); got.Way != "pl → en" {
		t.Errorf("flipped back: %+v", got)
	}
	if got := nuts.asked(); !reflect.DeepEqual(got, []string{"en:pl|hotel", "en-pl|hotel", "pl-en|hotel"}) {
		t.Errorf("nuts was given %q", got)
	}
	if m.Pair != "en:pl" {
		t.Error("Ctrl+Tab changed the pair")
	}

	// Where nuts could not say, Ctrl+Tab goes from the first language into
	// the second.
	m2, s2 := open(t)
	failing := &fakeNuts{fail: errors.New("detection failed")}
	m2.Translator, m2.Pair = failing.translate, "de:pl"
	add(t, s2, store.New{Content: "ok"})
	m2.Open(nil)
	m2.Mode = Preview
	m2.Translation(m2.Entries[0])
	if got := arrive(t, m2); got.Note != "Not translated: detection failed" {
		t.Errorf("failed: %+v", got)
	}
	if _, _, err := m2.Other(m2.Entries[0]); err == nil || err.Error() != "Not translated: detection failed" {
		t.Errorf("Shift+Enter on a failed one: %v", err)
	}
	m2.Flip()
	arrive(t, m2)
	if got := failing.asked(); got[len(got)-1] != "de-pl|ok" {
		t.Errorf("nuts was given %q", got)
	}
}

func TestHelpWithNuts(t *testing.T) {
	m, _ := open(t)
	m.Translator = (&fakeNuts{}).translate
	keys, search := m.Help()
	var all []string
	for _, l := range append(keys, search...) {
		all = append(all, l[0]+" "+l[1])
	}
	text := strings.Join(all, "\n")
	for _, want := range []string{"Ctrl+Tab", "/nuts en-pl", "/nuts en", "translation"} {
		if !strings.Contains(text, want) {
			t.Errorf("the help with nuts lacks %q", want)
		}
	}
	if len(keys) != len(HelpKeys)+1 || len(search) != len(HelpSearch)+2 {
		t.Error("the help lost a line")
	}
}

// While translation is on, a new text copy is translated as it is recorded,
// in the background, and the preview has it at once. Nothing else goes to
// nuts at copy: no picture, no files, no link, no secret; and with
// translation off nothing does. A copy that nuts failed on is tried again
// when it is shown.
func TestTranslatedAtCopy(t *testing.T) {
	m, s := open(t)
	nuts := &fakeNuts{}
	m.Translator = nuts.translate
	arrived := make(chan struct{}, 10)
	m.Arrived = func() { arrived <- struct{}{} }
	wait := func() {
		t.Helper()
		select {
		case <-arrived:
		case <-time.After(10 * time.Second):
			t.Fatal("the translation at copy never came")
		}
	}
	polish := add(t, s, store.New{Content: "Dzień dobry"})
	m.Ahead(polish)
	if got := nuts.asked(); len(got) != 0 {
		t.Fatalf("with translation off nuts was given %q", got)
	}

	m.Pair = "en:pl"
	for _, n := range []store.New{
		{Content: "a password", Secret: true},
		{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"},
		{Content: "https://example.com/"},
		{Kind: store.Picture, PNG: []byte("png"), Width: 2, Height: 2},
		{Kind: store.File, Content: "C:\\a.txt"},
	} {
		m.Ahead(add(t, s, n))
	}
	tagged := add(t, s, store.New{Content: "my pin"})
	if _, err := s.Retag(tagged.ID, []string{store.SecretTag}, nil); err != nil {
		t.Fatal(err)
	}
	tagged, _ = s.Get(tagged.ID)
	m.Ahead(tagged)
	m.Ahead(polish)
	wait()
	if got := nuts.asked(); !reflect.DeepEqual(got, []string{"en:pl|Dzień dobry"}) {
		t.Errorf("at copy nuts was given %q", got)
	}

	// The popup comes up: the translation is there, without nuts.
	m.Open(nil)
	m.Mode = Preview
	m.Select(slices.IndexFunc(m.Entries, func(e store.Entry) bool { return e.ID == polish.ID }))
	if got, _ := m.Translation(polish); got.Way != "pl → en" || got.Text != "[en] Dzień dobry" {
		t.Errorf("the preview of a text translated at copy: %+v", got)
	}
	if n := len(nuts.asked()); n != 1 {
		t.Errorf("nuts was asked %d times", n)
	}

	// nuts fails at copy: the entry is translated when it is shown.
	nuts.mu.Lock()
	nuts.fail = errors.New("the endpoint is not reachable")
	nuts.mu.Unlock()
	night := add(t, s, store.New{Content: "Dobranoc, śpij dobrze"})
	m.Ahead(night)
	wait()
	nuts.mu.Lock()
	nuts.fail = nil
	nuts.mu.Unlock()
	m.Open(nil)
	m.Select(slices.IndexFunc(m.Entries, func(e store.Entry) bool { return e.ID == night.ID }))
	if got := arrive(t, m); got.Text != "[en] Dobranoc, śpij dobrze" {
		t.Errorf("shown after it failed at copy: %+v", got)
	}
	if got := nuts.asked(); len(got) != 3 || got[1] != got[2] {
		t.Errorf("nuts was given %q", got)
	}
}

// How the preview shows a text with its translation is a setting, and one
// only where nuts is: stacked out of the box, side by side once Enter
// switches it, and remembered in config.json.
func TestTheLayoutSetting(t *testing.T) {
	m, _ := open(t)
	c := newSetup(t, m)
	row := func() (Row, bool) {
		for _, r := range m.Set.Rows {
			if r.Is == SetTranslation {
				return r, true
			}
		}
		return Row{}, false
	}
	m.Open(nil)
	m.Command('S')
	if _, ok := row(); ok {
		t.Fatal("without nuts the settings have a row for translation")
	}
	m.Escape()

	m.Translator = (&fakeNuts{}).translate
	m.Open(nil)
	m.Command('S')
	r, ok := row()
	if !ok || !strings.HasPrefix(r.Value, "stacked") || m.Beside {
		t.Fatalf("out of the box: %+v, beside %v", r, m.Beside)
	}
	for m.Set.Row().Is != SetTranslation {
		m.SettingsMove(1)
	}
	m.SettingsEnter()
	if r, _ := row(); !strings.HasPrefix(r.Value, "side by side") || !m.Beside || app.LoadConfig(c.dir).Translation != app.SideBySide {
		t.Errorf("after Enter: %+v, beside %v, config %q", r, m.Beside, app.LoadConfig(c.dir).Translation)
	}
	m.SettingsEnter()
	if r, _ := row(); !strings.HasPrefix(r.Value, "stacked") || m.Beside || app.LoadConfig(c.dir).Translation != "" {
		t.Errorf("after Enter again: %+v, beside %v", r, m.Beside)
	}
}

// held has three texts copied while translation is on and nuts is held back
// at the first: the other two wait in the queue. It gives them, and a
// channel that gets a token each time one of the three is done.
func held(t *testing.T, m *Model, s *store.Store, nuts *fakeNuts) ([]store.Entry, chan struct{}) {
	t.Helper()
	done := make(chan struct{}, 16)
	m.Arrived = func() { done <- struct{}{} }
	var copies []store.Entry
	for _, text := range []string{"one", "two", "three"} {
		e := add(t, s, store.New{Content: text})
		copies = append(copies, e)
		m.Ahead(e)
	}
	for range 500 {
		if len(nuts.asked()) == 1 {
			return copies, done
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("nuts was never asked")
	return nil, nil
}

func finished(t *testing.T, done chan struct{}, n int) {
	t.Helper()
	for range n {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("a translation at copy never finished")
		}
	}
}

// Off means off: what was queued at copy before translation was turned off,
// or before another mode was turned on, never reaches nuts, and what was
// translated leaves memory with its mode. A text that became a secret while
// it waited does not reach nuts either, and neither does one the popup's
// list still has from before it became one.
func TestOffMeansOff(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(m *Model)
	}{
		{"the tray", func(m *Model) { m.SwitchTranslation() }},
		{"/nuts off", func(m *Model) { m.SetQuery("/nuts off"); m.RunNuts() }},
		{"/nuts en", func(m *Model) { m.SetQuery("/nuts en"); m.RunNuts() }},
		{"/nuts de-pl", func(m *Model) { m.SetQuery("/nuts de-pl"); m.RunNuts() }},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, s := open(t)
			nuts := &fakeNuts{hold: make(chan struct{})}
			m.Translator = nuts.translate
			m.Open(nil)
			m.SetQuery("/nuts en-pl")
			m.RunNuts()
			copies, done := held(t, m, s, nuts)
			c.change(m)
			close(nuts.hold)
			finished(t, done, 3)
			if got := nuts.asked(); !slices.Equal(got, []string{"en:pl|one"}) {
				t.Errorf("nuts was given %q", got)
			}
			if len(m.translations.got) != 0 {
				t.Errorf("%d translations of the mode before are kept", len(m.translations.got))
			}
			if !m.Translating() {
				return
			}
			// The new mode translates them when they are shown.
			m.Translation(copies[1])
			for range 500 {
				if len(nuts.asked()) == 2 {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			if got := nuts.asked(); len(got) != 2 || got[1] != m.Pair+"|two" {
				t.Errorf("in the new mode nuts was given %q", got)
			}
		})
	}

	t.Run("a secret", func(t *testing.T) {
		m, s := open(t)
		nuts := &fakeNuts{hold: make(chan struct{})}
		m.Translator = nuts.translate
		m.Open(nil)
		m.SetQuery("/nuts en-pl")
		m.RunNuts()
		copies, done := held(t, m, s, nuts)
		m.Open(nil) // the list has the three as they are now
		if _, err := s.Retag(copies[1].ID, []string{"#secret"}, nil); err != nil {
			t.Fatal(err)
		}
		close(nuts.hold)
		finished(t, done, 3)
		if got := nuts.asked(); !slices.Equal(got, []string{"en:pl|one", "en:pl|three"}) {
			t.Errorf("nuts was given %q", got)
		}
		// Shown from the list, which has it as no secret yet.
		if got, _ := m.Translation(copies[1]); got.Note != "A secret is not translated." || got.Text != "" {
			t.Errorf("a secret now: %+v", got)
		}
		if _, _, err := m.Other(copies[1]); err == nil || err.Error() != "A secret is not translated." {
			t.Errorf("Shift+Enter on a secret now: %v", err)
		}
		for _, e := range m.Entries {
			if e.ID == copies[1].ID && !e.Secret() {
				t.Error("the list still has it as no secret")
			}
		}
		// One translated before it became a secret: Shift+Enter goes by the
		// entry as the history has it, and pastes no translation of it.
		now, err := s.Retag(copies[2].ID, []string{"#secret"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := m.Other(now); err == nil {
			t.Error("Shift+Enter pasted the translation of a secret")
		}
		if got := nuts.asked(); len(got) != 2 {
			t.Errorf("nuts was given %q", got)
		}
	})
}

// A Shift+Enter that waits for nuts is for the spot it was pressed at: the
// mode and the way Ctrl+Tab asked for are part of it.
func TestTheSpotHasTheMode(t *testing.T) {
	m, s := open(t)
	m.Translator = (&fakeNuts{}).translate
	add(t, s, store.New{Content: "hotel"})
	m.Open(nil)
	m.SetQuery("/nuts en-pl")
	m.RunNuts()
	was := m.Spot()
	m.Flip()
	if m.Spot() == was {
		t.Error("Ctrl+Tab left the spot as it was")
	}
	m.Flip()
	was = m.Spot()
	m.SwitchTranslation()
	if m.Spot() == was {
		t.Error("turned off, the spot is as it was")
	}
	m.SwitchTranslation()
	was = m.Spot()
	m.SetQuery("/nuts en")
	m.RunNuts()
	if m.Spot() == was {
		t.Error("another mode, the spot is as it was")
	}
}
