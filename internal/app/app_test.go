package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestConfigAndState(t *testing.T) {
	dir := t.TempDir()
	c := LoadConfig(dir)
	if len(c.Personas) != 1 || c.Active != c.Personas[0] || c.Hotkey != "Ctrl+`" {
		t.Errorf("out of the box: %+v", c)
	}
	if err := WriteDefaultConfig(dir); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "config.json")); !strings.Contains(string(raw), `"hotkey": "Ctrl+`+"`"+`"`) {
		t.Errorf("the default config doesn't show the hotkey: %s", raw)
	}

	file := filepath.Join(dir, "config.json")
	os.WriteFile(file, []byte(`{"personas": ["Wojtek-Work", "@wojtek-private", "two words"], "active": "nobody", "hotkey": " Ctrl+Alt+V ", "later": {"kept": true}}`), 0o600)
	c = LoadConfig(dir)
	if !reflect.DeepEqual(c.Personas, []string{"wojtek-work", "wojtek-private"}) || c.Active != "wojtek-work" || c.Hotkey != "Ctrl+Alt+V" {
		t.Errorf("read: %+v", c)
	}
	if err := SetActive(dir, "Wojtek-Private"); err != nil {
		t.Fatal(err)
	}
	c = LoadConfig(dir)
	raw, _ := os.ReadFile(file)
	if c.Active != "wojtek-private" || c.Hotkey != "Ctrl+Alt+V" || !strings.Contains(string(raw), `"kept": true`) || !strings.Contains(string(raw), "Wojtek-Work") {
		t.Errorf("after SetActive: %+v\n%s", c, raw)
	}

	if s := LoadState(dir); !reflect.DeepEqual(s, State{View: "plain"}) {
		t.Errorf("nothing remembered: %+v", s)
	}
	state := State{View: "columns", Persona: "wojtek-work", Preview: Place{Moved: true, DX: -40, DY: 120, Width: 1200, Height: 800}}
	if err := SaveState(dir, state); err != nil {
		t.Fatal(err)
	}
	if s := LoadState(dir); !reflect.DeepEqual(s, state) {
		t.Errorf("remembered: %+v", s)
	}
	// That pictures stay private is said once, and what the popup
	// remembered stays beside it.
	first, err := FirstNoReader(dir)
	again, _ := FirstNoReader(dir)
	state.ToldNoReader = true
	if s := LoadState(dir); err != nil || !first || again || !reflect.DeepEqual(s, state) {
		t.Errorf("told once: first %v, again %v, %v, remembered %+v", first, again, err, s)
	}
	// What an earlier nclip remembered of the preview, a place for each
	// screen, is not read as a place of this one.
	os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"view": "columns", "preview": {"\\\\.\\DISPLAY1": {"screen": "\\\\.\\DISPLAY1", "x": 5, "y": 6, "width": 700, "height": 500}}}`), 0o600)
	if s := LoadState(dir); !reflect.DeepEqual(s, State{View: "columns"}) {
		t.Errorf("an earlier nclip's state: %+v", s)
	}
	os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"view": "sideways"`), 0o600)
	if s := LoadState(dir); s.View != "plain" {
		t.Errorf("a broken state file: %+v", s)
	}
}
