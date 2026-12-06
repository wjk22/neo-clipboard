// Package popup is what the popup knows and does, without a window: the
// search, the list and its selection, the two views, the personas, the
// panel with the preview or the details, marking, tagging, the trash,
// viewing a secret, the help and the settings. The window in internal/ui draws it
// and hands it the keys.
package popup

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/wjk22/neo-clipboard/internal/query"
	"github.com/wjk22/neo-clipboard/internal/secret"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// Store is the part of the history the popup uses.
type Store interface {
	Find(store.Filter) ([]store.Entry, error)
	Get(id int64) (store.Entry, error)
	Retag(id int64, add, off []string) (store.Entry, error)
	Tags() ([]string, error)
	Path(store.Entry) string
	Trash(id int64) error
	Restore(id int64) error
	Delete(id int64) error
	Relabel(from, to string) error
}

// Mode is what the popup shows.
type Mode int

const (
	List     Mode = iota // the search field and the entries
	Preview              // the list, and beside it one entry, whole
	Details              // the list, and beside it one entry's particulars
	Tagging              // the line that takes tags
	Help                 // the keys and the search, over the list
	Settings             // the settings, in the list's place
)

// Form is the form an entry is pasted in.
type Form int

const (
	Whole     Form = iota // as it was copied: Enter
	PlainText             // the text of it: Shift+Enter
	OneLine               // the text of it on one line: Ctrl+Enter
)

// page is how many entries are read at a time; the list reads on as the
// selection nears its end. Pinned entries are read all at once, up to
// pinsMost of them.
const (
	page     = 200
	pinsMost = 1000
)

// Model is the popup's state.
type Model struct {
	Store Store
	Now   func() time.Time
	Setup *Setup // what the settings page changes; without it there is no such page

	Personas []string // the people's personas, from the config; AIs are not among them
	Persona  string   // whose copies are listed; "" for everyone's
	Active   string   // the persona new copies are recorded for
	Columns  bool     // the two-column view instead of the plain lines

	Mode     Mode
	Query    string
	Note     string // what is wrong with the query or the last command
	Done     string // what the last command did, where that is not plain to see
	Entries  []store.Entry
	Selected int
	Tag      string // what is typed into the tag line
	Set      Page   // the settings page, while it is up

	Translator Translator // nuts, where it is installed; nil where it isn't
	Pair       string     // the two languages /nuts turned translation on for, as "en:pl"; "" while it is off
	Last       string     // the pair translation was last on for, kept while it is off; "" if it never was
	Arrived    func()     // a translation came: the popup is drawn again
	Beside     bool       // the preview shows a translation beside its text, not under it

	back   Mode    // where the tag line was opened from
	more   bool    // the history has entries beyond those read
	stale  bool    // the list is not what the search field asks for
	trash  bool    // the list is the trash's
	pins   int     // so many entries at the top of the list are there because they are pinned
	marked []int64 // the marked entries, in the order they were marked in
	viewed int64   // the secret that is shown for real, while it is selected
	known  []string
	tagged []int64  // the entries the tag line was opened on
	shown  []string // the tags the line showed when it opened
	words  [][]rune // the words of the search, as Marks looks for them
	asked  []string // the tags the search names

	translations translations
}

// Open starts a new use of the popup: an empty search, the newest entry
// selected, nothing marked, no secret shown.
func (m *Model) Open(personas []string) {
	m.Personas = personas
	if m.Persona != "" && !slices.Contains(personas, m.Persona) {
		m.Persona = ""
	}
	m.Mode, m.Query, m.Tag, m.Note, m.Done, m.viewed, m.marked = List, "", "", "", "", 0, nil
	m.reload()
}

// lowerT is the T of a date with a time, typed in lower case: capitals are
// commands in the popup, so the search field never holds one, and the
// grammar, like Neo's, takes the capital only.
var lowerT = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})t(\d{2}:\d{2})`)

// What the search field takes that is no term of the grammar, each a word
// with a slash: /? brings up the help, /trash makes the list the trash's,
// /nuts turns translation on and off where nuts is installed (see
// translate.go), and /t, /p, /l, /f and /s are short for the type tags, which query.Expand
// writes out.
const (
	helpWord  = "/?"
	trashWord = "/trash"
	textWord  = "/t"
)

// SetQuery searches for what the search field holds. /? among it is not
// kept: it brings up the help, and the search is what it was without it.
func (m *Model) SetQuery(text string) {
	if terms := strings.Fields(text); slices.Contains(terms, helpWord) {
		text = strings.Join(slices.DeleteFunc(terms, func(t string) bool { return t == helpWord }), " ")
		m.Mode = Help
	}
	same := slices.Equal(strings.Fields(text), strings.Fields(m.Query))
	m.Query = text
	if !same {
		m.reload() // a space more or less asks for nothing else, and leaves the selection where it is
	}
}

// Listed reports whether the popup shows its list with the search field
// above it, alone or with the panel beside it: where the search is typed
// and an entry is marked, thrown away and pasted.
func (m *Model) Listed() bool { return m.listed() }

func (m *Model) filter() (store.Filter, error) {
	f := store.Filter{Copier: m.Persona, Limit: page}
	var terms []string
	nuts, _ := m.nutsAt()
	for i, t := range strings.Fields(m.Query) {
		switch {
		case nuts >= 0 && (i == nuts || i == nuts+1):
			continue // /nuts and its languages: not words to search for
		case m.Translator != nil && strings.HasPrefix(nutsWord, t):
			continue // the start of /nuts
		case t == trashWord:
			f.Trash = true
			continue
		case t != textWord && strings.HasPrefix(trashWord, t):
			continue // the start of /? or /trash, not a word to search for
		case strings.HasPrefix(t, "@!"):
			t = lowerT.ReplaceAllString(t, "${1}T${2}")
		}
		terms = append(terms, t)
	}
	var err error
	f.Query, err = query.Parse(query.Expand(terms), m.Now())
	return f, err
}

// find reads the list for a filter: the pinned entries it finds first, the
// most recently pinned at the top, then the others, the newest first. The
// trash has no pins: it is a heap by age. With before, it reads on behind
// the entry of that number, where there are no pins any more.
func (m *Model) find(f store.Filter, before int64) (pins, rest []store.Entry, err error) {
	if !f.Trash {
		if before == 0 {
			p := f
			p.Pins, p.Limit = store.PinsOnly, pinsMost
			if pins, err = m.Store.Find(p); err != nil {
				return nil, nil, err
			}
		}
		f.Pins = store.PinsOut
	}
	f.Before = before
	rest, err = m.Store.Find(f)
	return pins, rest, err
}

// reload reads the list anew. A query that can't be read yet, as while a
// date is being typed, leaves the list as it is and says why; the list is
// stale until a query reads again.
func (m *Model) reload() {
	f, err := m.filter()
	if err == nil {
		var pins, rest []store.Entry
		if pins, rest, err = m.find(f, 0); err == nil {
			if f.Trash != m.trash {
				// What is marked in the history is not marked in the trash,
				// where Del deletes for good.
				m.marked = nil
			}
			m.Entries, m.pins, m.more, m.trash = append(pins, rest...), len(pins), len(rest) == page, f.Trash
			m.Selected, m.Note, m.Done, m.stale = 0, "", "", false
			m.words, m.asked = needles(f.Words), f.Tags
			if len(m.Entries) == 0 && (m.Mode == Preview || m.Mode == Details) {
				m.Mode = List // nothing is left to show of an entry: back to the list, which says so
			}
			m.settle()
			return
		}
	}
	m.Note, m.Done, m.stale = err.Error(), "", true
}

// refresh reads the list anew and keeps the selection on the entry it was
// on, or at its place in the list if that entry is no longer in it.
func (m *Model) refresh() {
	e, _ := m.Current()
	at, viewed := m.Selected, m.viewed
	m.reload()
	m.Selected = max(0, min(len(m.Entries)-1, at))
	for i := range m.Entries {
		if m.Entries[i].ID == e.ID {
			m.Selected = i
		}
	}
	if e.ID != 0 && e.Secret() && viewed == e.ID {
		m.viewed = viewed // still selected, still shown
	}
	m.settle()
}

// Stale reports that the list is not what the search field asks for: the
// query can't be read, and the entries are those of the last one that
// could. They are shown, but none of them is to be pasted for this query.
func (m *Model) Stale() bool { return m.stale }

// Trash reports that the list is the trash's.
func (m *Model) Trash() bool { return m.trash }

// Pins is how many entries at the top of the list are there because they
// are pinned.
func (m *Model) Pins() int { return m.pins }

// Move moves the selection by a number of entries, as far as the list goes.
func (m *Model) Move(by int) {
	m.Selected = max(0, min(len(m.Entries)-1, m.Selected+by))
	m.settle()
	if m.more && m.Selected >= len(m.Entries)-page/4 {
		f, err := m.filter()
		if err != nil {
			return
		}
		_, older, err := m.find(f, m.Entries[len(m.Entries)-1].ID)
		if err != nil {
			m.Note = err.Error()
			return
		}
		m.Entries, m.more = append(m.Entries, older...), len(older) == page
	}
}

// Current is the selected entry.
func (m *Model) Current() (store.Entry, bool) {
	if m.Selected < 0 || m.Selected >= len(m.Entries) {
		return store.Entry{}, false
	}
	return m.Entries[m.Selected], true
}

// Spot is where the popup is: what it searches for and for whom, what is
// selected and marked, and what it shows; with translation, the mode it is
// in and the way Ctrl+Tab asked for the selected entry. Something that was
// asked for at one spot and takes a while is meant for that spot only.
type Spot struct {
	query, persona string
	mode           Mode
	selected       int
	id             int64
	marks          int
	stale          bool
	pair           string
	way            Way
}

// Spot is where the popup is now.
func (m *Model) Spot() Spot {
	e, _ := m.Current()
	return Spot{m.Query, m.Persona, m.Mode, m.Selected, e.ID, len(m.marked), m.stale, m.Pair, m.translations.ways[e.ID]}
}

// More reports whether the history has entries beyond those in the list.
func (m *Model) More() bool { return m.more }

// ToggleView switches between the plain lines and the two columns.
func (m *Model) ToggleView() { m.Columns = !m.Columns }

// CyclePersona goes on to the next persona: everyone, then each persona in
// turn, then everyone again. It lists that persona's copies, and new copies
// are that persona's from then on; "everyone" leaves them whose they were.
func (m *Model) CyclePersona() {
	next := slices.Index(m.Personas, m.Persona) + 1 // "" is not among them: 0
	if next >= len(m.Personas) {
		m.Persona = ""
	} else {
		m.Persona = m.Personas[next]
		m.Active = m.Persona
	}
	m.reload()
}

// SetActive makes new copies a persona's, as the tray's menu does. A list
// of one persona's copies becomes the list of this one's; a list of
// everyone's stays.
func (m *Model) SetActive(persona string) {
	m.Active = persona
	if m.Persona != "" && m.Persona != persona {
		m.Persona = persona
		m.reload()
	}
}

// listed reports whether the popup shows its list, alone or with the panel
// beside it: where an entry can be marked, thrown away and pasted.
func (m *Model) listed() bool { return m.Mode == List || m.Mode == Preview || m.Mode == Details }

// Left is the left arrow: it opens the details, and it closes the preview.
// Right is the right arrow: it opens the preview, and it closes the details.
// So the list lies between the two, and two steps lead from one to the
// other.
func (m *Model) Left()  { m.step(Details, Preview) }
func (m *Model) Right() { m.step(Preview, Details) }

func (m *Model) step(opens, closes Mode) {
	_, ok := m.Current()
	switch {
	case m.Mode == closes:
		m.Mode = List
	case m.Mode == List && ok:
		m.Mode = opens
	default:
		return
	}
	m.Note, m.Done = "", ""
}

// ToggleMark marks the selected entry, or takes its mark off, and goes on to the
// next one. What is marked is tagged, thrown away and pasted together; it
// stays marked while the search changes, until the popup goes away.
func (m *Model) ToggleMark() {
	e, ok := m.Current()
	if !ok || !m.listed() {
		return
	}
	if i := slices.Index(m.marked, e.ID); i >= 0 {
		m.marked = slices.Delete(m.marked, i, i+1)
	} else {
		m.marked = append(m.marked, e.ID)
	}
	m.Note, m.Done = "", ""
	m.Move(1)
}

// Marked says the how-manieth an entry was marked, or 0 if it is not.
func (m *Model) Marked(id int64) int { return slices.Index(m.marked, id) + 1 }

// MarkedCount is how many entries are marked.
func (m *Model) MarkedCount() int { return len(m.marked) }

// Chosen are the entries a command is for: the marked ones in the order
// they were marked in, or without any the selected one.
func (m *Model) Chosen() []int64 {
	if len(m.marked) > 0 {
		return slices.Clone(m.marked)
	}
	if e, ok := m.Current(); ok {
		return []int64{e.ID}
	}
	return nil
}

// gone is what the popup says about an entry it was asked about that is not
// in the history any more.
const gone = "This entry is no longer in the history."

// Delete is the Del key. In the history it moves the chosen entries to the
// trash, where /trash shows them and Shift+R brings them back; in the trash it
// deletes them for good, with their picture files. Neither asks first.
func (m *Model) Delete() {
	ids := m.Chosen()
	if len(ids) == 0 || !m.listed() || m.stale {
		return
	}
	act, did := m.Store.Trash, "moved to the trash; /trash shows it"
	if m.trash {
		act, did = m.Store.Delete, "deleted for good"
	}
	m.act(ids, act, did)
}

// act does something to each of the chosen entries that takes them out of
// the list, and says what was done. One that is gone already is passed over.
func (m *Model) act(ids []int64, do func(int64) error, did string) {
	m.Note, m.Done = "", ""
	var done, out []int64
	for _, id := range ids {
		switch err := do(id); {
		case errors.Is(err, store.ErrNotFound):
			out = append(out, id) // gone already
		case err != nil:
			m.Note = err.Error()
		default:
			done, out = append(done, id), append(out, id)
		}
	}
	m.drop(out)
	m.marked = nil
	switch {
	case m.Note != "":
	case len(done) == 1:
		m.Done = store.Number(done[0]) + " was " + did
	case len(done) > 1:
		m.Done = fmt.Sprintf("%d entries were %s", len(done), strings.Replace(did, "shows it", "shows them", 1))
	default:
		m.Note = gone
	}
}

// drop takes entries out of the list as it is read, and leaves the
// selection at its place.
func (m *Model) drop(ids []int64) {
	kept := m.Entries[:0]
	pins := m.pins
	for i, e := range m.Entries {
		if slices.Contains(ids, e.ID) {
			if i < m.pins {
				pins--
			}
			continue
		}
		kept = append(kept, e)
	}
	m.Entries, m.pins = kept, pins
	m.Selected = max(0, min(len(m.Entries)-1, m.Selected))
	m.settle()
	if len(m.Entries) == 0 && (m.Mode == Preview || m.Mode == Details) {
		m.Mode = List
	}
}

// Command runs one of the capital-letter commands: P preview, D details,
// T tag, V view a secret, R restore in the trash, S settings. A second P or
// D goes back to the list, and a second V hides the secret again.
func (m *Model) Command(letter rune) {
	if letter == 'S' && m.listed() {
		m.openSettings()
		return
	}
	e, ok := m.Current()
	if !ok || !m.listed() {
		return
	}
	m.Note, m.Done = "", ""
	switch letter {
	case 'P':
		m.Mode = toggle(m.Mode, Preview)
	case 'D':
		m.Mode = toggle(m.Mode, Details)
	case 'T':
		m.openTags()
	case 'R':
		switch {
		case !m.trash:
			m.Note = "Shift+R restores an entry in the trash, which /trash shows. Shift+V shows a secret."
		case !m.stale:
			m.act(m.Chosen(), m.Store.Restore, "restored")
		}
	case 'V':
		switch {
		case !e.Secret():
			m.Note = "Shift+V shows a secret; this entry is none."
		case m.viewed == e.ID:
			m.viewed = 0
		default:
			m.viewed = e.ID
		}
	}
}

// openTags opens the tag line for the chosen entries. The line opens with
// the tags they have, each with its sign and a space behind the last: the
// next one is typed right on, and one that is deleted comes off. They are
// the tags the entries have in the history now, not the ones the list read
// when it came up: a picture may have been read since and found to hold a
// secret. For several entries they are the tags any of them has.
func (m *Model) openTags() {
	known, err := m.Store.Tags()
	if err != nil {
		m.Note = err.Error()
		return
	}
	var tagged []int64
	shown := []string{}
	for _, id := range m.Chosen() {
		now, err := m.Store.Get(id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			continue
		case err != nil:
			m.Note = err.Error()
			return
		}
		m.Replace(now)
		tagged = append(tagged, id)
		for _, t := range now.Tags {
			if !store.Fixed(t) && !slices.Contains(shown, t) {
				shown = append(shown, t)
			}
		}
	}
	if len(tagged) == 0 {
		m.Note = gone
		return
	}
	slices.Sort(shown)
	own := ""
	for _, t := range shown {
		own += "#" + t + " "
	}
	m.known, m.back, m.Mode, m.Tag = known, m.Mode, Tagging, own
	m.tagged, m.shown = tagged, shown
}

// Tagged are the entries the tag line is open for.
func (m *Model) Tagged() []int64 { return m.tagged }

func toggle(now, to Mode) Mode {
	if now == to {
		return List
	}
	return to
}

// Escape goes one step back: from the tag line to where it was opened, from
// the preview, the details, the help or the settings to the list. From the
// list it reports that the popup is to be hidden.
func (m *Model) Escape() (hide bool) {
	m.Note, m.Done = "", ""
	switch m.Mode {
	case Tagging:
		m.Mode = m.back
	case Settings:
		if m.Set.back() {
			m.Mode = List
		} else {
			m.rows() // the recovery words are put away: their row says Show again
		}
	case Preview, Details, Help:
		m.Mode = List
	default:
		return true
	}
	return false
}

// Behind is what the popup shows under the tag line: the list, the preview
// or the details.
func (m *Model) Behind() Mode {
	if m.Mode == Tagging {
		return m.back
	}
	return m.Mode
}

// Panel reports whether the popup has its panel up, the window beside it
// that shows the selected entry: its preview or its details.
func (m *Model) Panel() bool { return m.Behind() == Preview || m.Behind() == Details }

// Hidden reports whether an entry is a secret that is not shown for real:
// Shift+V shows the selected one, until the selection moves.
func (m *Model) Hidden(e store.Entry) bool { return e.Secret() && e.ID != m.viewed }

// settle is called where the selection may have moved: a secret that was
// shown for real is hidden again once another entry is selected.
func (m *Model) settle() {
	if e, ok := m.Current(); !ok || e.ID != m.viewed {
		m.viewed = 0
	}
}

// Select selects the entry at a place in the list, as a click does.
func (m *Model) Select(at int) {
	m.Selected = max(0, min(len(m.Entries)-1, at))
	m.settle()
}

// Text is an entry's content as the popup may show it: a secret masked,
// its start, eight stars and its end, until Shift+V shows it. A secret
// picture has no such form; the preview shows none of it until then.
func (m *Model) Text(e store.Entry) string {
	if m.Hidden(e) && e.Kind != store.Picture {
		return secret.Mask(e.Content)
	}
	return e.Content
}

// Line is an entry on one line.
func (m *Model) Line(e store.Entry) string {
	if m.Hidden(e) && e.Kind != store.Picture {
		return secret.Mask(e.Content)
	}
	return e.Summary()
}

// Kind is an entry's type as the popup shows it: with the line count of a
// longer text, as in text:148, but not for a secret that is hidden, of
// which nothing tells the size.
func (m *Model) Kind(e store.Entry) string {
	if m.Hidden(e) {
		return e.Kind
	}
	return e.KindLabel()
}

// Written is what is written in a picture, as the popup may show it: all of
// it, and a secret picture's text masked until Shift+V shows it. It is
// nothing for a picture without text, and for one that was not looked at
// yet.
func (m *Model) Written(e store.Entry) string {
	if e.Kind != store.Picture || e.Text == "" {
		return ""
	}
	if m.Hidden(e) {
		return secret.Mask(e.Text)
	}
	return e.Text
}

// WrittenMarks are Marks for a piece of what Written gives. A hidden
// secret's text has none.
func (m *Model) WrittenMarks(e store.Entry, text string) []Mark {
	if m.Hidden(e) {
		return nil
	}
	return m.Marks(text)
}

// Replace puts an entry as it is now in the place of the one with its
// number: its picture's text has been read meanwhile.
func (m *Model) Replace(e store.Entry) {
	for i := range m.Entries {
		if m.Entries[i].ID == e.ID {
			m.Entries[i] = e
		}
	}
}

// MarksIn are Marks for a piece of an entry's content as Text and Line give
// it. A hidden secret has none: the search does not look into a secret's
// content, and its mask is not that.
func (m *Model) MarksIn(e store.Entry, text string) []Mark {
	if m.Hidden(e) && e.Kind != store.Picture {
		return nil
	}
	return m.Marks(text)
}

// When is an entry's date and time as the list shows it.
func When(e store.Entry) string { return e.At.Local().Format("2006-01-02 15:04") }

// TagLine is an entry's tags for the second row of the right column: the
// tags people gave first, then the format and the program. The type is on
// the row above.
func TagLine(e store.Entry) string {
	var given, format, app []string
	for _, t := range e.Tags {
		switch {
		case strings.HasPrefix(t, "type:"):
		case strings.HasPrefix(t, "format:"):
			format = append(format, "#"+t)
		case strings.HasPrefix(t, "app:"):
			app = append(app, "#"+t)
		default:
			given = append(given, "#"+t)
		}
	}
	return strings.Join(slices.Concat(given, format, app), " ")
}

// Detail is one line of an entry's details. Written says that it is a line
// of what is written in a picture, which the search looks into.
type Detail struct {
	Name, Value string
	Written     bool
}

// Details are the selected entry's particulars. Of a secret that is hidden
// they don't tell the size: not its characters, its lines or its files.
func (m *Model) Details(e store.Entry) []Detail {
	app := ""
	if e.App != "" {
		app = "#app:" + e.App
	}
	d := []Detail{
		{Name: "Number", Value: store.Number(e.ID)},
		{Name: "Type", Value: e.Kind},
		{Name: "Copied", Value: e.At.Local().Format("2006-01-02 15:04:05")},
		{Name: "App", Value: app},
		{Name: "Window", Value: e.Title},
	}
	switch e.Kind {
	case store.Picture:
		size := fmt.Sprintf("%d×%d pixels", e.Width, e.Height)
		if info, err := os.Stat(m.Store.Path(e)); err == nil {
			size += ", " + bytes(info.Size())
		}
		d = append(d, Detail{Name: "Size", Value: size}, Detail{Name: "Path", Value: m.Store.Path(e)})
		// What is written in it, all of it, line by line.
		switch {
		case !e.Read:
			d = append(d, Detail{Name: "Text", Value: "(not read yet)"})
		case e.Text == "":
			d = append(d, Detail{Name: "Text", Value: "(none)"})
		default:
			for i, line := range strings.Split(m.Written(e), "\n") {
				name := ""
				if i == 0 {
					name = "Text"
				}
				d = append(d, Detail{Name: name, Value: line, Written: !m.Hidden(e)})
			}
		}
	case store.File:
		if m.Hidden(e) {
			// The paths are this entry's content.
			d = append(d, Detail{Name: "Path", Value: secret.Mask(e.Content)})
			break
		}
		d = append(d, Detail{Name: "Size", Value: plural(e.Lines, "file")})
		for i, p := range strings.Split(e.Content, "\n") {
			name := ""
			if i == 0 {
				name = "Path"
			}
			d = append(d, Detail{Name: name, Value: p})
		}
	default:
		if !m.Hidden(e) {
			d = append(d, Detail{Name: "Size", Value: plural(len([]rune(e.Content)), "character") + ", " + plural(e.Lines, "line")})
		}
	}
	var tags []string
	for _, t := range e.Tags {
		tags = append(tags, "#"+t)
	}
	return append(d, Detail{Name: "Who", Value: "@" + e.Copier}, Detail{Name: "Tags", Value: strings.Join(tags, " ")})
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func bytes(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d bytes", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.0f KB", float64(n)/1000)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1e6)
}

// SetTag takes what the tag line holds.
func (m *Model) SetTag(text string) { m.Tag = strings.ToLower(text) }

// Completion offers known tags for the word being typed in the tag line:
// the rest of the best one, and the best few whole.
func (m *Model) Completion() (rest string, offers []string) {
	typed, word := m.typedTags()
	if word == "" {
		return "", nil
	}
	for _, t := range m.known {
		if strings.HasPrefix(t, word) && t != word && !slices.Contains(typed, t) {
			if offers = append(offers, t); len(offers) == 6 {
				break
			}
		}
	}
	if len(offers) > 0 {
		rest = offers[0][len(word):]
	}
	return rest, offers
}

// typedTags splits the tag line into the tags that are complete and the
// word still being typed, both without their #.
func (m *Model) typedTags() (done []string, word string) {
	fields := strings.Fields(m.Tag)
	if len(fields) == 0 || strings.HasSuffix(m.Tag, " ") {
		word = ""
	} else {
		word, fields = strings.TrimPrefix(fields[len(fields)-1], "#"), fields[:len(fields)-1]
	}
	for _, f := range fields {
		done = append(done, strings.TrimPrefix(f, "#"))
	}
	return done, word
}

// Complete finishes the word being typed with the best known tag.
func (m *Model) Complete() {
	rest, _ := m.Completion()
	m.Tag += rest
}

// ApplyTag saves the tag line for the entries it was opened on, and closes
// the line: a tag that was typed is added, one that was deleted from the
// line comes off, #secret too. Only what was changed in the line is changed
// on an entry: a tag it got while the line was open, which the line never
// showed, stays, as do #app: and #type:, which are not in the line; and of
// several entries each keeps the tags that were left in the line as it has
// them or has them not. A tag that can't be one leaves the line open and
// says why.
func (m *Model) ApplyTag() {
	want, word := m.typedTags()
	if word != "" {
		want = append(want, word)
	}
	var add, off []string
	for _, t := range want {
		if !slices.Contains(m.shown, t) {
			add = append(add, t)
		}
	}
	for _, t := range m.shown {
		if !slices.Contains(want, t) {
			off = append(off, t)
		}
	}
	saved := 0
	for _, id := range m.tagged {
		tagged, err := m.Store.Retag(id, add, off)
		switch {
		case errors.Is(err, store.ErrNotFound):
			continue
		case err != nil:
			m.Note = err.Error()
			return
		}
		m.Replace(tagged)
		saved++
	}
	if saved == 0 {
		m.Note = gone
		return
	}
	m.Mode, m.Tag, m.Note = m.back, "", ""
	if slices.Contains(add, store.PinTag) || slices.Contains(off, store.PinTag) {
		m.refresh() // a pin has another place in the list
	}
}
