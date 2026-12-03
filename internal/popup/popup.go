// Package popup is what the popup knows and does, without a window: the
// search, the list and its selection, the two views, the personas, the
// preview, the details, tagging and revealing. The window in internal/ui
// draws it and hands it the keys.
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
}

// Mode is what the popup shows.
type Mode int

const (
	List    Mode = iota // the search field and the entries
	Preview             // one entry, whole
	Details             // one entry's particulars
	Tagging             // the line that takes tags for one entry
)

// page is how many entries are read at a time; the list reads on as the
// selection nears its end.
const page = 200

// Model is the popup's state.
type Model struct {
	Store Store
	Now   func() time.Time

	Personas []string // the people's personas, from the config; AIs are not among them
	Persona  string   // whose copies are listed; "" for everyone's
	Active   string   // the persona new copies are recorded for
	Columns  bool     // the two-column view instead of the plain lines

	Mode     Mode
	Query    string
	Note     string // what is wrong with the query or the last command
	Entries  []store.Entry
	Selected int
	Tag      string // what is typed into the tag line

	back     Mode // where the tag line was opened from
	more     bool // the history has entries beyond those read
	stale    bool // the list is not what the search field asks for
	revealed map[int64]bool
	known    []string
	tagged   int64    // the entry the tag line was opened on
	shown    []string // the tags the line showed when it opened
	words    [][]rune // the words of the search, as Marks looks for them
	asked    []string // the tags the search names
}

// Open starts a new use of the popup: an empty search, the newest entry
// selected, nothing revealed.
func (m *Model) Open(personas []string) {
	m.Personas = personas
	if m.Persona != "" && !slices.Contains(personas, m.Persona) {
		m.Persona = ""
	}
	m.Mode, m.Query, m.Tag, m.Note, m.revealed = List, "", "", "", nil
	m.reload()
}

// lowerT is the T of a date with a time, typed in lower case: capitals are
// commands in the popup, so the search field never holds one, and the
// grammar, like Neo's, takes the capital only.
var lowerT = regexp.MustCompile(`(\d{4}-\d{2}-\d{2})t(\d{2}:\d{2})`)

// SetQuery searches for what the search field holds.
func (m *Model) SetQuery(text string) {
	if text == m.Query {
		return
	}
	m.Query = text
	m.reload()
}

func (m *Model) filter() (store.Filter, error) {
	terms := strings.Fields(m.Query)
	for i, t := range terms {
		if strings.HasPrefix(t, "@!") {
			terms[i] = lowerT.ReplaceAllString(t, "${1}T${2}")
		}
	}
	q, err := query.Parse(terms, m.Now())
	return store.Filter{Query: q, Copier: m.Persona, Limit: page}, err
}

// reload reads the list anew. A query that can't be read yet, as while a
// date is being typed, leaves the list as it is and says why; the list is
// stale until a query reads again.
func (m *Model) reload() {
	f, err := m.filter()
	if err == nil {
		var found []store.Entry
		if found, err = m.Store.Find(f); err == nil {
			m.Entries, m.more, m.Selected, m.Note, m.stale = found, len(found) == page, 0, "", false
			m.words, m.asked = needles(f.Words), f.Tags
			if len(found) == 0 && (m.Mode == Preview || m.Mode == Details) {
				m.Mode = List // nothing is left to show of an entry: back to the list, which says so
			}
			return
		}
	}
	m.Note, m.stale = err.Error(), true
}

// Stale reports that the list is not what the search field asks for: the
// query can't be read, and the entries are those of the last one that
// could. They are shown, but none of them is to be pasted for this query.
func (m *Model) Stale() bool { return m.stale }

// Move moves the selection by a number of entries, as far as the list goes.
func (m *Model) Move(by int) {
	m.Selected = max(0, min(len(m.Entries)-1, m.Selected+by))
	if m.more && m.Selected >= len(m.Entries)-page/4 {
		f, err := m.filter()
		if err != nil {
			return
		}
		f.Before = m.Entries[len(m.Entries)-1].ID
		older, err := m.Store.Find(f)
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
// selected, and what it shows. Something that was asked for at one spot and
// takes a while is meant for that spot only.
type Spot struct {
	query, persona string
	mode           Mode
	selected       int
	id             int64
	stale          bool
}

// Spot is where the popup is now.
func (m *Model) Spot() Spot {
	e, _ := m.Current()
	return Spot{m.Query, m.Persona, m.Mode, m.Selected, e.ID, m.stale}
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

// Command runs one of the capital-letter commands: P preview, D details,
// T tag, R reveal. A second P or D goes back to the list.
func (m *Model) Command(letter rune) {
	e, ok := m.Current()
	if !ok || m.Mode == Tagging {
		return
	}
	m.Note = ""
	switch letter {
	case 'P':
		m.Mode = toggle(m.Mode, Preview)
	case 'D':
		m.Mode = toggle(m.Mode, Details)
	case 'T':
		known, err := m.Store.Tags()
		if err != nil {
			m.Note = err.Error()
			return
		}
		// The line opens with the tags the entry has, each with its sign
		// and a space behind the last: the next one is typed right on,
		// and one that is deleted comes off. They are the tags it has in
		// the history now, not the ones the list read when it came up: a
		// picture may have been read since and found to hold a secret.
		now, err := m.Store.Get(e.ID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			m.Note = "This entry is no longer in the history."
			return
		case err != nil:
			m.Note = err.Error()
			return
		}
		m.Replace(now)
		own, shown := "", []string{}
		for _, t := range now.Tags {
			if !store.Fixed(t) {
				own += "#" + t + " "
				shown = append(shown, t)
			}
		}
		m.known, m.back, m.Mode, m.Tag = known, m.Mode, Tagging, own
		m.tagged, m.shown = now.ID, shown
	case 'R':
		if !e.Secret() {
			m.Note = "R reveals a secret; this entry is none"
			return
		}
		if m.revealed == nil {
			m.revealed = map[int64]bool{}
		}
		m.revealed[e.ID] = !m.revealed[e.ID]
	}
}

func toggle(now, to Mode) Mode {
	if now == to {
		return List
	}
	return to
}

// Escape goes one step back: from the tag line to where it was opened, from
// the preview or the details to the list. From the list it reports that the
// popup is to be hidden.
func (m *Model) Escape() (hide bool) {
	m.Note = ""
	switch m.Mode {
	case Tagging:
		m.Mode = m.back
	case Preview, Details:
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

// Hidden reports whether an entry is a secret that has not been revealed.
func (m *Model) Hidden(e store.Entry) bool { return e.Secret() && !m.revealed[e.ID] }

// Text is an entry's content as the popup may show it: a secret as its first
// four and last two characters until it is revealed. A secret picture has no
// such form; the preview shows none of it until then.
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

// Written is what is written in a picture, as the popup may show it: all of
// it, and of a secret picture's text the first four and the last two
// characters until it is revealed. It is nothing for a picture without text,
// and for one that was not looked at yet.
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
// it. A hidden secret has none: what is left of it are a few characters and
// a sign, and the search does not look into a secret's content.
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

// Details are the selected entry's particulars.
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
		d = append(d, Detail{Name: "Size", Value: plural(e.Lines, "file")})
		if m.Hidden(e) {
			// The paths are this entry's content.
			d = append(d, Detail{Name: "Path", Value: secret.Mask(e.Content)})
			break
		}
		for i, p := range strings.Split(e.Content, "\n") {
			name := ""
			if i == 0 {
				name = "Path"
			}
			d = append(d, Detail{Name: name, Value: p})
		}
	default:
		d = append(d, Detail{Name: "Size", Value: plural(len([]rune(e.Content)), "character") + ", " + plural(e.Lines, "line")})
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

// ApplyTag saves the tag line for the entry it was opened on, and closes
// the line: a tag that was typed is added, one that was deleted from the
// line comes off, #secret too. Only what was changed in the line is changed
// on the entry: a tag it got while the line was open, which the line never
// showed, stays, as do #app: and #type:, which are not in the line. A tag
// that can't be one leaves the line open and says why.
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
	tagged, err := m.Store.Retag(m.tagged, add, off)
	switch {
	case errors.Is(err, store.ErrNotFound):
		m.Note = "This entry is no longer in the history."
		return
	case err != nil:
		m.Note = err.Error()
		return
	}
	m.Replace(tagged)
	m.Mode, m.Tag, m.Note = m.back, "", ""
}
