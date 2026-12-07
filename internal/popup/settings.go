package popup

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/wjk22/neo-clipboard/internal/app"
)

// Setup is what the settings page reads and changes outside the popup. The
// program around it says how.
type Setup struct {
	Config       func() app.Config      // config.json as it is now
	Save         func(app.Config) error // writes it, and the watcher goes by it at once; an error changed nothing
	Autostart    func() bool            // whether nclipd starts when the user signs in
	SetAutostart func(bool) error
	// Where the desktop keeps the hotkey and not config.json, as KDE does:
	// the hotkey as the desktop has it, and what opens the desktop's own
	// page to change it. Nil where the hotkey is nclip's to set.
	Hotkey       func() string
	ChangeHotkey func() error
	// Where typing Ctrl+V takes the desktop's leave: SetTyping switches
	// between Enter typing it and Enter only copying. Nil where nobody is
	// asked.
	SetTyping func(bool) error
	Words     func() ([]string, error) // the 24 recovery words
	Show      func(path string) error  // opens a folder, or a file to edit
	Pictures  string                   // where the pictures are
	File      string                   // config.json
}

// PasteKeys are the keys that paste, and pasteLeave says whose leave typing
// them takes, for the row of the settings that says what Enter does.
var PasteKeys, pasteLeave = func() (string, string) {
	if runtime.GOOS == "darwin" {
		return "Cmd+V", "the leave of macOS, under Privacy & Security in its settings, which it asks you for once"
	}
	return "Ctrl+V", "the desktop's leave, which it asks you for once"
}()

// StartName is what the row is called that has nclipd start when the user
// signs in.
var StartName = map[bool]string{true: "Start with Windows", false: "Start at login"}[runtime.GOOS == "windows"]

// Setting is what a row of the settings page is about.
type Setting int

const (
	SetPersona Setting = iota
	SetNewPersona
	SetHotkey
	SetAutostart
	SetIgnore
	SetKeep
	SetWords
	SetPictures
	SetFile
	SetPaste
	SetTranslation
	SetTheme
)

// systemLook is what the Theme row calls the look it follows.
var systemLook = map[string]string{"windows": "Windows", "darwin": "macOS"}[runtime.GOOS]

// Row is one line of the settings page.
type Row struct {
	Is          Setting
	Name, Value string
	Persona     string // of a persona's row
	Hint        string // what the keys do on it
}

// Page is the settings page: its rows, the selected one, and the line that
// takes a name or a value while it is open.
type Page struct {
	Rows     []Row
	Selected int
	Editing  bool
	Asks     string   // what the line is for
	Edit     string   // what it holds
	Words    []string // the recovery words, while they are shown

	config   app.Config
	renaming string // the persona that gets a new name; none for a new persona
}

// Label is what the open line sets, to stand before it.
func (p *Page) Label() string {
	switch row := p.Row(); {
	case row.Is == SetPersona:
		return "rename @" + row.Persona
	case row.Is == SetNewPersona:
		return "new persona"
	default:
		return strings.ToLower(row.Name)
	}
}

// back is Esc on the page: it closes the line, or puts the recovery words
// away, and reports whether nothing of the kind was open, so that the page
// itself is left.
func (p *Page) back() (leave bool) {
	switch {
	case p.Editing:
		p.Editing, p.Edit = false, ""
	case p.Words != nil:
		p.Words = nil
	default:
		return true
	}
	return false
}

// Row is the selected row.
func (p *Page) Row() Row {
	if p.Selected < 0 || p.Selected >= len(p.Rows) {
		return Row{}
	}
	return p.Rows[p.Selected]
}

func (m *Model) openSettings() {
	m.Note, m.Done = "", ""
	if m.Setup == nil {
		m.Note = "There are no settings here."
		return
	}
	m.Set = Page{config: m.Setup.Config()}
	m.rows()
	m.Mode = Settings
}

// rows writes the page's rows from the configuration as it is.
func (m *Model) rows() {
	p, c := &m.Set, m.Set.config
	p.Rows = p.Rows[:0]
	for _, name := range c.Personas {
		value := ""
		if name == c.Active {
			value = "default: new copies are this persona's"
		}
		p.Rows = append(p.Rows, Row{Is: SetPersona, Name: "@" + name, Value: value, Persona: name,
			Hint: "Enter make default   Shift+R rename   Del remove   Ctrl+↑ Ctrl+↓ order"})
	}
	on := "off"
	if m.Setup.Autostart() {
		on = "on"
	}
	ignore := "none"
	if len(c.Ignore) > 0 {
		ignore = strings.Join(c.Ignore, ", ")
	}
	keep := "forever"
	if c.KeepDays > 0 {
		keep = plural(c.KeepDays, "day")
	}
	words := "Show"
	if p.Words != nil {
		words = "Hide"
	}
	hotkey := Row{Is: SetHotkey, Name: "Hotkey", Value: c.Hotkey, Hint: "Enter change"}
	if m.Setup.ChangeHotkey != nil {
		hotkey.Hint = "Enter change it, in the desktop's own settings"
		if hotkey.Value = m.Setup.Hotkey(); hotkey.Value == "" {
			hotkey.Value = "none: the desktop has given nclip no hotkey"
		}
	}
	p.Rows = append(p.Rows,
		Row{Is: SetNewPersona, Name: "+ New persona", Hint: "Enter name it"},
		hotkey,
		Row{Is: SetAutostart, Name: StartName, Value: on, Hint: "Enter switch on or off"},
	)
	if m.Setup.SetTyping != nil {
		paste := "types " + PasteKeys + " into the window"
		if c.Paste == "copy" {
			paste = "copies only: you press " + PasteKeys
		}
		p.Rows = append(p.Rows, Row{Is: SetPaste, Name: "Enter", Value: paste, Hint: "Enter switch: typing takes " + pasteLeave})
	}
	p.Rows = append(p.Rows,
		Row{Is: SetIgnore, Name: "Apps to ignore", Value: ignore, Hint: "Enter change: copies from these programs are not recorded"},
		Row{Is: SetKeep, Name: "Keep history", Value: keep, Hint: "Enter change: older entries are deleted for good; #keep and #pin stay"},
	)
	if m.Translator != nil {
		layout := "stacked: the translation under the text"
		if c.Translation == app.SideBySide {
			layout = "side by side: the text on the left, the translation on the right"
		}
		p.Rows = append(p.Rows, Row{Is: SetTranslation, Name: "Translation", Value: layout, Hint: "Enter switch: how the preview shows a text with its translation"})
	}
	theme := "system: dark or light as " + cmp.Or(systemLook, "the desktop") + " is"
	switch c.Theme {
	case app.ThemeLight:
		theme = "light"
	case app.ThemeDark:
		theme = "dark"
	}
	p.Rows = append(p.Rows,
		Row{Is: SetTheme, Name: "Theme", Value: theme, Hint: "Enter switch: system, light, dark"},
		Row{Is: SetWords, Name: "Recovery words", Value: words, Hint: "Enter show or hide the 24 words that open the history"},
		Row{Is: SetPictures, Name: "Pictures folder", Value: m.Setup.Pictures, Hint: "Enter open"},
		Row{Is: SetFile, Name: "Config file", Value: m.Setup.File, Hint: "Enter open: all of this, to edit by hand"},
	)
	p.Selected = max(0, min(len(p.Rows)-1, p.Selected))
}

// save writes a changed configuration; the popup goes by it at once.
func (m *Model) save(c app.Config) bool {
	if err := m.Setup.Save(c); err != nil {
		m.Note = err.Error()
		return false
	}
	// As the file has it now: cleaned, and with a default that is there.
	c = m.Setup.Config()
	m.Set.config, m.Personas, m.Active, m.Beside = c, c.Personas, c.Active, c.Translation == app.SideBySide
	if m.Persona != "" && !slices.Contains(c.Personas, m.Persona) {
		m.Persona = ""
		m.reload() // the list was that persona's
	}
	m.rows()
	return true
}

// SettingsMove moves the selection on the settings page.
func (m *Model) SettingsMove(by int) {
	p := &m.Set
	if !p.Editing {
		p.Selected = max(0, min(len(p.Rows)-1, p.Selected+by))
		m.Note = ""
	}
}

// SettingsOrder moves the selected persona up or down in the order
// Shift+Tab goes through them.
func (m *Model) SettingsOrder(by int) {
	p := &m.Set
	to := p.Selected + by
	if p.Editing || p.Row().Is != SetPersona || to < 0 || to >= len(p.config.Personas) {
		return
	}
	m.Note = ""
	c := p.config
	c.Personas = slices.Clone(c.Personas)
	c.Personas[p.Selected], c.Personas[to] = c.Personas[to], c.Personas[p.Selected]
	if m.save(c) {
		p.Selected = to
	}
}

// SettingsDelete takes the selected persona out of the switch. The copies
// it made keep its name, and @name still finds them.
func (m *Model) SettingsDelete() {
	p := &m.Set
	row := p.Row()
	if p.Editing || row.Is != SetPersona {
		return
	}
	m.Note = ""
	c := p.config
	if len(c.Personas) == 1 {
		m.Note = "One persona stays: new copies are someone's."
		return
	}
	c.Personas = slices.DeleteFunc(slices.Clone(c.Personas), func(n string) bool { return n == row.Persona })
	if c.Active == row.Persona {
		c.Active = c.Personas[0]
	}
	m.save(c)
}

// SettingsCommand is a capital letter on the settings page: R gives the
// selected persona another name.
func (m *Model) SettingsCommand(letter rune) {
	p := &m.Set
	if row := p.Row(); letter == 'R' && !p.Editing && row.Is == SetPersona {
		m.Note = ""
		p.Editing, p.Asks, p.Edit, p.renaming = true, "its new name", row.Persona, row.Persona
	}
}

// SetEdit takes what the settings' line holds.
func (m *Model) SetEdit(text string) { m.Set.Edit = text }

// SettingsEnter is Enter on the settings page: on a row it does what the
// row is for, and in the line it saves what the line holds. What can't be
// saved leaves the line open and says why.
func (m *Model) SettingsEnter() {
	p := &m.Set
	m.Note = ""
	row := p.Row()
	c := p.config
	if !p.Editing {
		switch row.Is {
		case SetPersona:
			c.Active = row.Persona
			m.save(c)
		case SetNewPersona:
			p.Editing, p.Asks, p.Edit, p.renaming = true, "its name, like wojtek-work", "", ""
		case SetHotkey:
			if m.Setup.ChangeHotkey != nil {
				if err := m.Setup.ChangeHotkey(); err != nil {
					m.Note = err.Error()
				}
				return
			}
			p.Editing, p.Asks, p.Edit = true, "like ctrl+` or ctrl+alt+v", c.Hotkey
		case SetPaste:
			if err := m.Setup.SetTyping(c.Paste == "copy"); err != nil {
				m.Note = err.Error()
			}
			p.config = m.Setup.Config()
			m.rows()
		case SetTranslation:
			c.Translation = map[bool]string{true: app.SideBySide}[c.Translation != app.SideBySide]
			m.save(c)
		case SetTheme:
			c.Theme = map[string]string{"": app.ThemeLight, app.ThemeLight: app.ThemeDark}[c.Theme]
			m.save(c)
		case SetIgnore:
			p.Editing, p.Asks, p.Edit = true, "programs as their #app: tags name them, like keepassxc, 1password; nothing for none", strings.Join(c.Ignore, ", ")
		case SetKeep:
			p.Editing, p.Asks, p.Edit = true, "days, like 90; nothing for forever", ""
			if c.KeepDays > 0 {
				p.Edit = strconv.Itoa(c.KeepDays)
			}
		case SetAutostart:
			if err := m.Setup.SetAutostart(!m.Setup.Autostart()); err != nil {
				m.Note = err.Error()
			}
			m.rows()
		case SetWords:
			if p.Words != nil {
				p.Words = nil
			} else if words, err := m.Setup.Words(); err != nil {
				m.Note = err.Error()
			} else {
				p.Words = words
			}
			m.rows()
		case SetPictures, SetFile:
			if err := m.Setup.Show(row.Value); err != nil {
				m.Note = err.Error()
			}
		}
		return
	}
	old, was, renamed, name := p.config, m.Persona, "", ""
	switch row.Is {
	case SetPersona, SetNewPersona:
		name = app.CleanName(p.Edit)
		switch {
		case name == "":
			m.Note = "A persona's name is one word."
			return
		case name == p.renaming:
		case slices.Contains(c.Personas, name):
			m.Note = "@" + name + " is a persona already."
			return
		case p.renaming == "":
			c.Personas = append(slices.Clone(c.Personas), name)
		default:
			c.Personas = slices.Clone(c.Personas)
			c.Personas[slices.Index(c.Personas, p.renaming)] = name
			if c.Active == p.renaming {
				c.Active = name
			}
			if m.Persona == p.renaming {
				m.Persona = name
			}
			renamed = p.renaming
		}
	case SetHotkey:
		c.Hotkey = strings.TrimSpace(p.Edit)
	case SetIgnore:
		c.Ignore = app.Programs(p.Edit)
	case SetKeep:
		days, err := keepDays(p.Edit)
		if err != nil {
			m.Note = err.Error()
			return
		}
		c.KeepDays = days
	}
	if !m.save(c) {
		m.Persona = was
		return
	}
	if renamed != "" {
		// The copies made under the old name go along: they are this
		// persona's, whatever it is called. The file comes first: where it
		// can't be written, nothing in the history is renamed either.
		if err := m.Store.Relabel(renamed, name); err != nil {
			m.Persona = was
			m.save(old) // and the old name is back in the file
			m.Note = err.Error()
			return
		}
	}
	if row.Is == SetNewPersona {
		p.Selected = len(p.config.Personas) - 1
	}
	p.Editing, p.Edit = false, ""
	m.reload() // a persona's name is in the list's filter
	m.Mode = Settings
}

// keepDays reads how long the history is kept: a number of days, and
// nothing, 0 or "forever" for all of it.
func keepDays(text string) (int, error) {
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(text)), "days"), "day"))
	if text == "" || text == "forever" {
		return 0, nil
	}
	days, err := strconv.Atoi(text)
	if err != nil || days < 0 {
		return 0, fmt.Errorf("%q is no number of days; nothing keeps the history forever", text)
	}
	return days, nil
}

// SettingsChanged is called when something outside the page changed a
// setting it shows, or took a change back: the page reads the configuration
// anew and says what happened.
func (m *Model) SettingsChanged(note string) {
	if m.Mode != Settings || m.Setup == nil {
		return
	}
	m.Set.config = m.Setup.Config()
	m.rows()
	m.Note = note
}
