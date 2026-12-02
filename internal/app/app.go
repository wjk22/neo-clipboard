// Package app is what nclip and nclipd share: where the history lives, who is
// copying, and the key that opens the history.
package app

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// Home is the folder that holds the history: %LOCALAPPDATA%\nclip, or the
// folder NCLIP_HOME names.
func Home() (string, error) {
	if dir := os.Getenv("NCLIP_HOME"); dir != "" {
		return filepath.Abs(dir)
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
}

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
	return c
}

// WriteDefaultConfig puts a config.json with the one default persona into
// the folder if there is none, so there is something to edit.
func WriteDefaultConfig(dir string) error {
	file := filepath.Join(dir, configName)
	if _, err := os.Stat(file); err == nil {
		return nil
	}
	raw, _ := json.MarshalIndent(LoadConfig(dir), "", "  ")
	return os.WriteFile(file, append(raw, '\n'), 0o600)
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

// LockedError: the history is there, but its key is not.
type LockedError struct {
	Dir    string
	Reason string
}

func (e *LockedError) Error() string {
	return fmt.Sprintf("The history in %s is locked: %s.\n`nclip restore` takes your 24 recovery words and opens it again.", e.Dir, e.Reason)
}

// Key returns the history's key from the user's key store.
func Key(dir string) ([]byte, error) {
	wrapped, err := os.ReadFile(filepath.Join(dir, keyName))
	if err != nil {
		return nil, err
	}
	key, err := Unprotect(wrapped)
	if err != nil || len(key) != 32 {
		return nil, &LockedError{dir, "its key was made for another Windows login and can't be read here"}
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
		return nil, &LockedError{dir, "its key is missing"}
	default:
		return nil, err
	}
	s, err := store.Open(dir, key)
	if errors.Is(err, store.ErrWrongKey) {
		return nil, &LockedError{dir, "the key on this computer belongs to another history"}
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
	tmp := filepath.Join(dir, keyName+".new")
	if err := os.WriteFile(tmp, wrapped, 0o600); err != nil {
		return hasHistory, err
	}
	return hasHistory, os.Rename(tmp, filepath.Join(dir, keyName))
}
