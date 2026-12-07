// Package app is what nclip and nclipd share: where the history lives, who is
// copying, and the key that opens the history.
package app

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// Version is set when the programs are built: "0.1.7 (3bc09b7)".
var Version = "dev"

// The key store of the logged-in user. Tests replace it.
var (
	Protect   = platform.Protect
	Unprotect = platform.Unprotect
)

const (
	keyName    = "key"
	configName = "config.json"
)

// Home is the folder that holds the history: %LOCALAPPDATA%\nclip on
// Windows, ~/.local/share/nclip on Linux (or where XDG_DATA_HOME points),
// ~/Library/Application Support/nclip on a Mac, or the folder NCLIP_HOME
// names.
func Home() (string, error) {
	if dir := os.Getenv("NCLIP_HOME"); dir != "" {
		return filepath.Abs(dir)
	}
	if runtime.GOOS == "linux" {
		// What the user makes and keeps; ~/.cache is for what may be thrown away.
		if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
			return filepath.Join(dir, "nclip"), nil
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "share", "nclip"), nil
	}
	if runtime.GOOS == "darwin" {
		// Where a Mac's programs keep what is the user's; ~/Library/Caches
		// is for what may be thrown away.
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Application Support", "nclip"), nil
	}
	base, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "nclip"), nil
}

// Config is config.json in the history's folder.
type Config struct {
	// Personas are the names a person copies under, e.g. wojtek-private and
	// wojtek-work. Out of the box there is one: the login name.
	Personas []string `json:"personas"`
	// Active is the persona new copies belong to.
	Active string `json:"active"`
	// Hotkey opens the popup from any program: "Ctrl+`", "Ctrl+Alt+V",
	// "Win+Shift+C", "Ctrl+F12". The ` stands for the key left of the 1,
	// whatever the keyboard layout prints on it.
	Hotkey string `json:"hotkey"`
	// Ignore are programs whose copies are not recorded, by the names their
	// #app: tags would have: "keepassxc".
	Ignore []string `json:"ignore"`
	// KeepDays is how many days an entry stays in the history; 0 keeps
	// everything. An entry tagged #keep or #pin stays whatever its age.
	KeepDays int `json:"keep_days"`
	// Paste is "copy" where Enter only puts an entry on the clipboard, for
	// the person to press Ctrl+V; without it Enter types Ctrl+V too. On
	// Linux that takes the desktop's leave, which it asks the person for
	// once: a no there writes "copy" here. Windows asks nobody and knows
	// no "copy".
	Paste string `json:"paste,omitempty"`
	// Translation is how the popup's preview shows a text with its
	// translation, where nuts is installed: "side by side", the text on the
	// left and the translation on the right; without it, stacked, the
	// translation under the text.
	Translation string `json:"translation,omitempty"`
	// Theme is the popup's look: "light" or "dark", whatever the system's
	// is; without it it is dark or light as the system is.
	Theme string `json:"theme,omitempty"`
}

// The looks Theme names. Without one, the system's counts.
const (
	ThemeLight = "light"
	ThemeDark  = "dark"
)

// Dark is whether the popup is dark; system is whether the system is.
func (c Config) Dark(system bool) bool {
	switch c.Theme {
	case ThemeLight:
		return false
	case ThemeDark:
		return true
	}
	return system
}

// SideBySide is Translation for a text beside its translation.
const SideBySide = "side by side"

// DefaultHotkey opens the popup when config.json names no other.
const DefaultHotkey = "Ctrl+`"

// LoadConfig reads the configuration. Whatever is missing or unreadable
// falls back to one persona, the login name.
func LoadConfig(dir string) Config {
	var c Config
	if raw, err := os.ReadFile(filepath.Join(dir, configName)); err == nil {
		json.Unmarshal(raw, &c)
	}
	var names []string
	for _, p := range c.Personas {
		if p = CleanName(p); p != "" {
			names = append(names, p)
		}
	}
	if len(names) == 0 {
		names = []string{platform.UserName()}
	}
	c.Personas = names
	c.Active = CleanName(c.Active)
	found := false
	for _, p := range names {
		found = found || p == c.Active
	}
	if !found {
		c.Active = names[0]
	}
	if c.Hotkey = strings.TrimSpace(c.Hotkey); c.Hotkey == "" {
		c.Hotkey = DefaultHotkey
	}
	c.Ignore = Programs(strings.Join(c.Ignore, " "))
	c.KeepDays = max(0, c.KeepDays)
	if c.Paste = strings.ToLower(strings.TrimSpace(c.Paste)); c.Paste != "copy" {
		c.Paste = ""
	}
	if c.Theme = strings.ToLower(strings.TrimSpace(c.Theme)); c.Theme != ThemeLight && c.Theme != ThemeDark {
		c.Theme = ""
	}
	return c
}

// Programs reads a list of programs as people write it, with commas or
// spaces between them, into the names their #app: tags have: lower case,
// without the tag's sign and without .exe.
func Programs(list string) []string {
	names := []string{}
	for _, n := range strings.FieldsFunc(strings.ToLower(list), func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		n = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(n, "#"), "app:"), ".exe")
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}

// ConfigFile is where config.json is.
func ConfigFile(dir string) string { return filepath.Join(dir, configName) }

// SaveConfig writes the configuration, in the order of its parts above.
// What else someone wrote into config.json stays in it.
func SaveConfig(dir string, c Config) error {
	file := ConfigFile(dir)
	all := map[string]json.RawMessage{}
	if raw, err := os.ReadFile(file); err == nil {
		json.Unmarshal(raw, &all)
	}
	known, _ := json.Marshal(c)
	var parts map[string]json.RawMessage
	json.Unmarshal(known, &parts)
	raw := []byte("{")
	write := func(name string, value json.RawMessage) {
		if len(raw) > 1 {
			raw = append(raw, ',')
		}
		quoted, _ := json.Marshal(name)
		raw = append(append(append(raw, quoted...), ':'), value...)
	}
	for _, name := range []string{"personas", "active", "hotkey", "ignore", "keep_days", "paste", "translation", "theme"} {
		if value, has := parts[name]; has { // "paste", "translation" and "theme" are there only where they say something
			write(name, value)
		}
		delete(all, name)
	}
	for _, name := range slices.Sorted(maps.Keys(all)) {
		write(name, all[name])
	}
	var out bytes.Buffer
	if err := json.Indent(&out, append(raw, '}'), "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	return replaceFile(file, out.Bytes())
}

// SetActive makes a persona the one new copies belong to. Everything else
// in config.json stays as it is, letter for letter.
func SetActive(dir, persona string) error {
	file := filepath.Join(dir, configName)
	all := map[string]json.RawMessage{}
	if raw, err := os.ReadFile(file); err == nil {
		json.Unmarshal(raw, &all)
	}
	c := LoadConfig(dir)
	if _, ok := all["personas"]; !ok {
		all["personas"], _ = json.Marshal(c.Personas)
	}
	if _, ok := all["hotkey"]; !ok {
		all["hotkey"], _ = json.Marshal(c.Hotkey)
	}
	all["active"], _ = json.Marshal(CleanName(persona))
	raw, _ := json.MarshalIndent(all, "", "  ")
	return replaceFile(file, append(raw, '\n'))
}

// State is what the popup remembers between two uses: state.json.
type State struct {
	// View is "plain" (one line per entry) or "columns".
	View string `json:"view"`
	// Persona is whose copies the popup lists; empty for everyone's.
	Persona string `json:"persona"`
	// Preview is what is remembered of the preview's window.
	Preview Place `json:"preview"`
	// ToldNoReader: the user was told, once, that pictures stay private
	// because Windows has no language to read them in.
	ToldNoReader bool `json:"told_no_reader,omitempty"`
	// Typing is the leave to type Ctrl+V that the desktop gave nclip on
	// Linux: the token by which its portal knows nclip again, so that it
	// asks the person once. On a Mac it is the build of nclip that had
	// macOS ask for its leave, so that each build has it asked once.
	Typing string `json:"typing,omitempty"`
	// Translate is the pair of languages /nuts turned translation on for,
	// as nuts takes it: "en:pl". Empty while it is off.
	Translate string `json:"translate,omitempty"`
	// TranslateLast is the pair translation was last on for, kept while it
	// is off, so that the tray's Translate line turns it on again.
	TranslateLast string `json:"translate_last,omitempty"`
}

// Place is where the preview's window was left by hand: its corner, counted
// from the popup's, if it was moved; and its size, if it was made another
// size. Both in the units of a screen without scaling, 96 to the inch.
type Place struct {
	Moved  bool `json:"moved,omitempty"`
	DX     int  `json:"dx,omitempty"`
	DY     int  `json:"dy,omitempty"`
	Width  int  `json:"width,omitempty"`
	Height int  `json:"height,omitempty"`
}

const stateName = "state.json"

// LoadState reads what the popup remembered; nothing remembered is the
// plain view of everyone's copies.
func LoadState(dir string) State {
	var s State
	if raw, err := os.ReadFile(filepath.Join(dir, stateName)); err == nil {
		json.Unmarshal(raw, &s)
	}
	if s.View != "columns" {
		s.View = "plain"
	}
	s.Persona = CleanName(s.Persona)
	return s
}

// FirstNoReader says whether this is the first time that the user is to be
// told that pictures stay private, because Windows has no language to read
// them in; and remembers that they were told. If that can't be remembered,
// it is not the first time: better never said than at every start.
func FirstNoReader(dir string) (bool, error) {
	s := LoadState(dir)
	if s.ToldNoReader {
		return false, nil
	}
	s.ToldNoReader = true
	if err := SaveState(dir, s); err != nil {
		return false, err
	}
	return true, nil
}

// SaveState remembers the popup's view and persona, and where its preview
// was left.
func SaveState(dir string, s State) error {
	raw, _ := json.MarshalIndent(s, "", "  ")
	return replaceFile(filepath.Join(dir, stateName), append(raw, '\n'))
}

// replaceFile writes a file whole or not at all.
func replaceFile(file string, content []byte) error {
	tmp := file + ".new"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// WriteDefaultConfig puts a config.json with the one default persona and
// every setting as it stands into the folder if there is none, so there is
// something to edit.
func WriteDefaultConfig(dir string) error {
	file := filepath.Join(dir, configName)
	if _, err := os.Stat(file); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return SaveConfig(dir, LoadConfig(dir))
}

// CleanName brings a copier's name into its stored form: lower case, no @,
// one word. It returns "" for a name that is none.
func CleanName(name string) string {
	name = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
	if strings.ContainsFunc(name, unicode.IsSpace) || strings.HasPrefix(name, "!") {
		return ""
	}
	return name
}

// LockedError: the history is there, but its key is not. With Closed the
// key is where it belongs and the user's key store is closed to this run:
// the recovery words are not what opens it.
type LockedError struct {
	Dir    string
	Reason string
	Closed bool
}

func (e *LockedError) Error() string {
	if e.Closed {
		return fmt.Sprintf("The history in %s is locked: %s.", e.Dir, e.Reason)
	}
	return fmt.Sprintf("The history in %s is locked: %s.\n`nclip restore` takes your 24 recovery words and opens it again.", e.Dir, e.Reason)
}

// Key returns the history's key from the user's key store.
func Key(dir string) ([]byte, error) {
	wrapped, err := os.ReadFile(filepath.Join(dir, keyName))
	if err != nil {
		return nil, err
	}
	key, err := Unprotect(wrapped)
	var closed *platform.LockedStore
	if errors.As(err, &closed) {
		return nil, &LockedError{dir, closed.Why, true}
	}
	if err != nil || len(key) != 32 {
		return nil, &LockedError{Dir: dir, Reason: "its key was made for another login or another computer and can't be read here"}
	}
	return key, nil
}

// OpenStore opens the history. The first time, it makes a random key and
// leaves it with the user's key store.
func OpenStore(dir string) (*store.Store, error) {
	key, err := Key(dir)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist) && !store.Exists(dir):
		if key, err = newKey(dir); err != nil {
			return nil, err
		}
	case errors.Is(err, os.ErrNotExist):
		return nil, &LockedError{Dir: dir, Reason: "its key is missing"}
	default:
		return nil, err
	}
	s, err := store.Open(dir, key)
	if errors.Is(err, store.ErrWrongKey) {
		return nil, &LockedError{Dir: dir, Reason: "the key on this computer belongs to another history"}
	}
	return s, err
}

func newKey(dir string) ([]byte, error) {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	wrapped, err := Protect(key)
	if err != nil {
		return nil, fmt.Errorf("the key can't be stored: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// nclip and nclipd may both start for the first time at once: the one
	// that creates the file wins, the other reads it.
	f, err := os.OpenFile(filepath.Join(dir, keyName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return Key(dir)
	}
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(wrapped); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return key, f.Close()
}

// Restore puts a key back into the user's key store, as after a new Windows
// installation or on a new computer. If a history is in the folder, the key
// must open it; nothing changes otherwise.
func Restore(dir string, key []byte) (hasHistory bool, err error) {
	if hasHistory = store.Exists(dir); hasHistory {
		s, err := store.Open(dir, key)
		if errors.Is(err, store.ErrWrongKey) {
			return true, errors.New("these words belong to another history; nothing was changed")
		}
		if err != nil {
			return true, err
		}
		s.Close()
	}
	wrapped, err := Protect(key)
	if err != nil {
		return hasHistory, fmt.Errorf("the key can't be stored: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return hasHistory, err
	}
	return hasHistory, replaceFile(filepath.Join(dir, keyName), wrapped)
}

// ErrNoReader: Windows has text recognition for none of the languages on
// this computer.
var ErrNoReader = platform.ErrNoReader

// ReadPicture reads what is written in a picture that was not looked at
// yet, stores it, and returns the entry as it is afterwards. A picture that
// was looked at already is returned as it is.
//
// A picture that can't be read stays one that was not looked at: it is
// tried again another time, and until then it is kept from AIs, as a
// picture is that nobody has read yet. That holds on a computer where
// Windows has no text recognition at all, too: nobody knows what is written
// in a picture there, so it stays unread, ErrNoReader says why, and it is
// read once Windows has a language to read it in. One case is different,
// because trying again can never help: a picture whose file is gone has
// nothing left to read, or to give to anyone, and is noted as looked at,
// without text.
func ReadPicture(s *store.Store, e store.Entry, recognize func(png []byte) (string, error)) (store.Entry, error) {
	if e.Kind != store.Picture || e.Read {
		return e, nil
	}
	png, err := os.ReadFile(s.Path(e))
	if errors.Is(err, os.ErrNotExist) {
		return s.SetText(e.ID, "")
	}
	if err != nil {
		return e, err
	}
	text, err := recognize(png)
	if err != nil {
		return e, err
	}
	return s.SetText(e.ID, text)
}
