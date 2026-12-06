package popup

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/wjk22/neo-clipboard/internal/store"
)

// Translation, where nuts, the translator of the n suite, is installed.
// /nuts en-pl turns it on for two languages, both ways, /nuts en for one,
// into which everything is translated, and /nuts off turns it off; it stays
// on until then. While it is on, the preview of a text shows the text with
// its translation, and Shift+Enter pastes the translation. nuts decides the
// way, and between two languages Ctrl+Tab translates the entry the other
// way where it decided wrong. A text nuts finds in the language it is to go
// into is shown as already in it. A new text copy is translated as it is
// recorded, in the background, so that the popup has it when it comes up;
// otherwise only the entry that is shown, or pasted, is translated. The
// translations are kept in memory, never in the history. A secret is never
// given to nuts. Where nuts is not installed, the popup knows no /nuts and
// says nothing of translation.

// Way is the way a text was translated: from a language into another.
type Way struct{ From, To string }

func (w Way) String() string {
	if w.From == "" {
		return ""
	}
	return w.From + " → " + w.To
}

// Translator is nuts: how is what it is given to know the languages by, a
// pair both ways as "en:pl", one way as "pl-en", or one language to
// translate everything into, as "en". It gives the
// translation and the way it took, or nuts' own reason why there is none.
type Translator func(how, text string) (string, Way, error)

// nutsWord turns translation on and off: /nuts en-pl, /nuts en, /nuts off.
const nutsWord = "/nuts"

// code is a language as BCP-47 writes it, in the lower case the search
// field has.
var code = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})*$`)

var errPair = errors.New("/nuts takes two languages, as /nuts en-pl, or with regions as /nuts en:pt-br, or one to translate everything into, as /nuts en; /nuts off turns it off")

// ParsePair reads the languages /nuts was given into what nuts takes: two
// as "en:pl", with a hyphen between them or, where a language has a region
// or a script, with a colon; or one language without either, as "en", into
// which everything is translated. The search field has no capitals, so a
// region gets them back here: pt-br is pt-BR.
func ParsePair(s string) (string, error) {
	s = strings.ToLower(s)
	if !strings.ContainsAny(s, ":-") && code.MatchString(s) {
		return s, nil
	}
	var a, b string
	if i := strings.Index(s, ":"); i >= 0 {
		a, b = s[:i], s[i+1:]
	} else if parts := strings.Split(s, "-"); len(parts) == 2 {
		a, b = parts[0], parts[1]
	}
	if !code.MatchString(a) || !code.MatchString(b) || a == b {
		return "", errPair
	}
	return canonical(a) + ":" + canonical(b), nil
}

// canonical is a language in the letters BCP-47 writes it with: the region
// in capitals, the script with one.
func canonical(code string) string {
	parts := strings.Split(code, "-")
	for i := 1; i < len(parts); i++ {
		switch p := parts[i]; len(p) {
		case 2:
			parts[i] = strings.ToUpper(p)
		case 4:
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "-")
}

// ShowPair is a pair as people see it, en⇄pl, and one language →en.
func ShowPair(pair string) string {
	if one(pair) {
		return "→" + pair
	}
	return strings.Replace(pair, ":", "⇄", 1)
}

// one reports whether translation goes into one language, not between two.
func one(pair string) bool { return pair != "" && !strings.Contains(pair, ":") }

// already reports whether nuts found a text in the language it was to go
// into: it names the same language on both sides of the way.
func (v *version) already() bool {
	return v.err == nil && v.way.From != "" && strings.EqualFold(v.way.From, v.way.To)
}

// Translating reports whether translation is on, and nuts there.
func (m *Model) Translating() bool { return m.Translator != nil && m.Pair != "" }

// Translates reports whether an entry has a translation while translation
// is on: a text has, and a secret one says why not. A picture, files and a
// link have none.
func (m *Model) Translates(e store.Entry) bool {
	return m.Translating() && (e.Kind == store.Text || e.Kind == store.Secret)
}

// translations are the texts nuts translated in the mode that is on, and
// the way Ctrl+Tab asked for an entry. They are the model's, under its lock;
// a version is written by the run of nuts and read once ready is closed.
type translations struct {
	pair  string // the mode they are for
	got   map[versionKey]*version
	ways  map[int64]Way
	queue chan func()   // the copies to translate, one after the other
	modes *atomic.Int64 // counts the changes of mode; read by the runs of nuts, without the lock
}

// changed is a change of mode: on, off, or another pair or language. What
// was translated belongs to the mode it was made in and leaves memory, and
// a run of nuts that was asked for before is not made.
func (m *Model) changed() {
	t := &m.translations
	if t.modes == nil {
		t.modes = new(atomic.Int64)
	}
	t.modes.Add(1)
	t.got, t.ways = nil, nil
}

// notAsked is why nuts was not asked after all, as the popup says it.
type notAsked string

func (n notAsked) Error() string { return string(n) }

const (
	askedOff    notAsked = "Translation was turned off or changed meanwhile."
	askedSecret notAsked = "A secret is not translated."
	askedGone   notAsked = "This entry is no longer in the history."
)

// translatable is whether nuts may be given an entry, as the history has it
// right before: it is still there, a text, and no secret. A tag can make it
// a secret while it waits.
func translatable(s Store, id int64) (store.Entry, error) {
	e, err := s.Get(id)
	switch {
	case err != nil:
		return e, askedGone
	case e.Kind != store.Text || e.Secret():
		return e, askedSecret
	}
	return e, nil
}

type versionKey struct {
	id  int64
	how string
}

type version struct {
	ready chan struct{}
	text  string
	way   Way
	err   error
	ahead bool // asked for at copy
}

// version is an entry's translation, the way it is to go: the one that is
// there, or one that nuts is asked for now. One that was asked for at copy
// and failed is asked for again.
func (m *Model) version(e store.Entry) *version {
	return m.ask(e, false)
}

func (m *Model) ask(e store.Entry, ahead bool) *version {
	t := &m.translations
	if t.modes == nil {
		t.modes = new(atomic.Int64)
	}
	if t.pair != m.Pair || t.got == nil {
		*t = translations{pair: m.Pair, got: map[versionKey]*version{}, ways: map[int64]Way{}, queue: t.queue, modes: t.modes}
	}
	how, one := m.Pair, t.ways[e.ID]
	if one.From != "" {
		how = one.From + "-" + one.To
	}
	k := versionKey{e.ID, how}
	if v := t.got[k]; v != nil && !(v.ahead && v.failed()) {
		return v
	}
	v := &version{ready: make(chan struct{}), ahead: ahead}
	if now, err := translatable(m.Store, e.ID); err != nil {
		if err != askedGone {
			m.Replace(now) // the list shows it as the history has it
		}
		v.err = err
		close(v.ready)
		t.got[k] = v
		return v
	}
	run, arrived, text, s := m.Translator, m.Arrived, e.Content, m.Store
	modes, mode := t.modes, t.modes.Load()
	job := func() {
		// Right before nuts: the mode is still the one it was asked in, and
		// the entry still one to translate.
		if modes.Load() != mode {
			v.err = askedOff
		} else if _, err := translatable(s, e.ID); err != nil {
			v.err = err
		} else {
			v.text, v.way, v.err = run(how, text)
		}
		if v.err == nil && v.way.From == "" {
			v.way = one // nuts names the way it took; one way, it is the one asked for
		}
		close(v.ready)
		if arrived != nil {
			arrived()
		}
	}
	if !ahead {
		t.got[k] = v
		go job()
		return v
	}
	if t.queue == nil {
		t.queue = make(chan func(), 64)
		go func(queue <-chan func()) {
			for job := range queue {
				job()
			}
		}(t.queue)
	}
	select {
	case t.queue <- job:
		t.got[k] = v
	default: // too many at once: this one is translated when it is shown
	}
	return v
}

// failed reports whether nuts is done with a version and gave none.
func (v *version) failed() bool {
	select {
	case <-v.ready:
		return v.err != nil
	default:
		return false
	}
}

// Ahead is a new copy, just recorded: while translation is on, a text is
// translated now, in the background and one after the other, so that the
// preview has it when the popup comes up. Nothing else is: no picture, no
// files, no link, and never a secret. The watcher must not wait for nuts,
// and does not.
func (m *Model) Ahead(e store.Entry) {
	if !m.Translating() || e.Kind != store.Text || e.Secret() {
		return
	}
	m.ask(e, true)
}

// Shown is an entry's translation as the preview shows it with the text:
// the way and the translation, or a note why there is none (yet). Flips
// says that Ctrl+Tab translates it the other way: between two languages.
type Shown struct {
	Way, Text, Note string
	Flips           bool
}

// Translation is what the preview shows beside an entry; nothing where it
// has no translation. It asks nuts for one that is not there.
func (m *Model) Translation(e store.Entry) (Shown, bool) {
	if !m.Translates(e) {
		return Shown{}, false
	}
	if e.Secret() {
		return Shown{Note: "A secret is not translated."}, true
	}
	v := m.version(e)
	select {
	case <-v.ready:
	default:
		return Shown{Note: "Translating " + ShowPair(m.Pair) + " …"}, true
	}
	var not notAsked
	if errors.As(v.err, &not) {
		return Shown{Note: string(not)}, true
	}
	if v.err != nil {
		return Shown{Note: "Not translated: " + v.err.Error()}, true
	}
	if v.already() {
		return Shown{Note: "already " + v.way.To}, true
	}
	return Shown{Way: v.way.String(), Text: v.text, Flips: !one(m.Pair)}, true
}

// TranslateError is why Shift+Enter has no translation to paste: words for
// the popup's last row.
type TranslateError struct{ Note string }

func (e TranslateError) Error() string { return e.Note }

// Other is what Shift+Enter pastes of a text while translation is on: its
// translation, the way the preview shows it. Where nuts is still at it,
// wait is closed when it is done.
func (m *Model) Other(e store.Entry) (text string, wait <-chan struct{}, err error) {
	if e.Secret() {
		return "", nil, TranslateError{"A secret is not translated; Enter pastes it as it is."}
	}
	v := m.version(e)
	select {
	case <-v.ready:
	default:
		return "", v.ready, nil
	}
	var not notAsked
	if errors.As(v.err, &not) {
		return "", nil, TranslateError{string(not)}
	}
	if v.err != nil {
		return "", nil, TranslateError{"Not translated: " + v.err.Error()}
	}
	if v.already() {
		return e.Content, nil, nil
	}
	return v.text, nil, nil
}

// Flip is Ctrl+Tab: the selected text is translated the other way than it
// was, for the times nuts took the wrong one, as with a word that is the
// same in both languages. Where no way is known yet, it is the first
// language of the pair into the second. The pair stays as it is. Into one
// language there is no other way, and it does nothing.
func (m *Model) Flip() {
	e, ok := m.Current()
	if !ok || !m.listed() || !m.Translates(e) || e.Secret() || one(m.Pair) {
		return
	}
	v := m.version(e)
	now := m.translations.ways[e.ID]
	if now.From == "" {
		select {
		case <-v.ready:
			now = v.way
		default:
		}
	}
	if now.From != "" {
		m.translations.ways[e.ID] = Way{now.To, now.From}
	} else {
		a, b, _ := strings.Cut(m.Pair, ":")
		m.translations.ways[e.ID] = Way{a, b}
	}
	m.Note, m.Done = "", ""
	m.version(e)
}

// nutsAt is where /nuts is among the words of the search, and the word
// behind it; -1 where it is not, or where there is no nuts.
func (m *Model) nutsAt() (at int, arg string) {
	if m.Translator == nil {
		return -1, ""
	}
	terms := strings.Fields(m.Query)
	at = slices.Index(terms, nutsWord)
	if at >= 0 && at+1 < len(terms) {
		arg = terms[at+1]
	}
	return at, arg
}

// RunNuts is Enter on a search that holds /nuts: /nuts en-pl turns
// translation on for the two languages, /nuts off turns it off. It reports
// whether it did; the search is then what it was without it. Esc does not
// turn it off: it is pressed too often.
func (m *Model) RunNuts() bool {
	at, arg := m.nutsAt()
	if at < 0 {
		return false
	}
	done := translationOff
	if arg == "off" {
		m.Pair = ""
	} else {
		pair, err := ParsePair(arg)
		if err != nil {
			m.Note, m.Done = err.Error(), ""
			return true
		}
		m.Pair, m.Last, done = pair, pair, translationOn(pair)
	}
	m.changed()
	terms := strings.Fields(m.Query)
	m.Query = strings.Join(slices.Delete(terms, at, min(at+2, len(terms))), " ")
	m.reload()
	m.Done = done
	return true
}

// What the popup's last row says once translation was turned off or on.
const translationOff = "Translation is off."

func translationOn(pair string) string {
	return "Translation is on, " + ShowPair(pair) + ": the preview shows it, Shift+Enter pastes it. /nuts off turns it off."
}

// SwitchTranslation is the tray's Translate line: it turns translation off,
// or on again for the pair it was last on for, as /nuts off and /nuts would,
// and the popup's last row says so. It reports whether it changed anything:
// before a pair was ever set there is nothing to turn on.
func (m *Model) SwitchTranslation() bool {
	switch {
	case m.Pair != "":
		m.Pair, m.Done = "", translationOff
	case m.Last != "":
		m.Pair, m.Done = m.Last, translationOn(m.Last)
	default:
		return false
	}
	m.Note = ""
	m.changed()
	return true
}

// NutsHint is what the last row says while /nuts is being typed.
func (m *Model) NutsHint() string {
	at, arg := m.nutsAt()
	switch {
	case at < 0:
		return ""
	case arg == "off":
		return "Enter turns translation off"
	case arg == "":
		return "/nuts en-pl translates between two languages, both ways; /nuts en everything into one; /nuts off turns it off"
	}
	if pair, err := ParsePair(arg); err == nil && one(pair) {
		return "Enter translates everything into " + pair
	} else if err == nil {
		return "Enter translates " + ShowPair(pair)
	}
	return errPair.Error()
}
