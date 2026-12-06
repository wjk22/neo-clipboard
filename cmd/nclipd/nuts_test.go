package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/wjk22/neo-clipboard/internal/platform"
	"github.com/wjk22/neo-clipboard/internal/popup"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// With NCLIP_FAKE_NUTS set, the test program is nuts, as nuts answers:
// the translation on stdout and its way on stderr, or a reason and exit 1.
// What it was given goes to the file the variable names.
func TestMain(m *testing.M) {
	if file := os.Getenv("NCLIP_FAKE_NUTS"); file != "" {
		in, _ := io.ReadAll(os.Stdin)
		how := os.Args[len(os.Args)-1]
		f, _ := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
		fmt.Fprintf(f, "%s|%s\n", how, in)
		f.Close()
		switch text := strings.TrimSpace(string(in)); {
		case text == "fail":
			fmt.Fprintln(os.Stderr, "nuts: the endpoint http://10.8.0.217:8080/v1 is not reachable")
			os.Exit(1)
		case !strings.ContainsAny(how, ":-"): // into one language
			from := "en"
			if strings.Contains(text, "ń") {
				from = "pl"
			}
			if from == how {
				fmt.Println(text)
			} else {
				fmt.Printf("[%s] %s\n", how, text)
			}
			fmt.Fprintf(os.Stderr, "nuts: %s → %s\n", from, how)
		case strings.Contains(how, "-"):
			from, to, _ := strings.Cut(how, "-")
			fmt.Printf("[%s] %s\n", to, text)
			fmt.Fprintf(os.Stderr, "nuts: %s → %s\n", from, to)
		case strings.Contains(text, "ń"):
			fmt.Printf("[en] %s\nsecond line\n", text)
			fmt.Fprintln(os.Stderr, "nuts: pl → en")
		default:
			fmt.Printf("[pl] %s\n", text)
			fmt.Fprintln(os.Stderr, "nuts: en → pl")
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// fakeNuts makes the test program nuts for translator, and gives what it
// was given so far.
func fakeNuts(t *testing.T) (popup.Translator, func() []string) {
	t.Helper()
	file := t.TempDir() + "/given"
	t.Setenv("NCLIP_FAKE_NUTS", file)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return translator(self), func() []string {
		raw, _ := os.ReadFile(file)
		if strings.TrimSpace(string(raw)) == "" {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
}

func TestTranslator(t *testing.T) {
	nuts, given := fakeNuts(t)
	if text, way, err := nuts("en:pl", "Dzień dobry"); err != nil || text != "[en] Dzień dobry\nsecond line" || way != (popup.Way{From: "pl", To: "en"}) {
		t.Errorf("Polish: %q %v %v", text, way, err)
	}
	if text, way, err := nuts("en:pl", "Good morning"); err != nil || text != "[pl] Good morning" || way.String() != "en → pl" {
		t.Errorf("English: %q %v %v", text, way, err)
	}
	if text, way, err := nuts("pl-en", "hotel"); err != nil || text != "[en] hotel" || way.String() != "pl → en" {
		t.Errorf("one way: %q %v %v", text, way, err)
	}
	if text, way, err := nuts("en", "Dzień dobry"); err != nil || text != "[en] Dzień dobry" || way.String() != "pl → en" {
		t.Errorf("into one language: %q %v %v", text, way, err)
	}
	if text, way, err := nuts("en", "Good morning"); err != nil || text != "Good morning" || way.String() != "en → en" {
		t.Errorf("already in it: %q %v %v", text, way, err)
	}
	// nuts' own reason, without "nuts:", and without what it was given.
	if text, _, err := nuts("en:pl", "fail"); err == nil || err.Error() != "the endpoint http://10.8.0.217:8080/v1 is not reachable" || text != "" {
		t.Errorf("failing: %q %v", text, err)
	}
	if got, want := given(), []string{"en:pl|Dzień dobry", "en:pl|Good morning", "pl-en|hotel", "en|Dzień dobry", "en|Good morning", "en:pl|fail"}; !reflect.DeepEqual(got, want) {
		t.Errorf("nuts was given %q, want %q", got, want)
	}
	// A program that isn't there.
	if _, _, err := translator(t.TempDir()+"/none")("en:pl", "x"); err == nil {
		t.Error("a missing nuts translated")
	}
}

// Shift+Enter while the popup translates: the translation of a text, with
// the system's line ends; what isn't a text as it was; a secret never.
func TestShiftEnterPastesTheTranslation(t *testing.T) {
	s, err := store.Open(t.TempDir(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	add := func(n store.New) int64 {
		if n.Kind == "" {
			n.Kind = store.Classify(n.Content, n.Secret)
		}
		n.Copier = "wojtek"
		e, err := s.Add(n)
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	polish := add(store.New{Content: "Dzień dobry"})
	english := add(store.New{Content: "Good morning"})
	link := add(store.New{Content: "https://example.com/"})
	token := add(store.New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"})
	failing := add(store.New{Content: "fail"})

	nuts, given := fakeNuts(t)
	m := &popup.Model{Store: s, Translator: nuts, Pair: "en:pl"}
	other := func(e store.Entry) (string, bool, error) {
		if !m.Translates(e) {
			return "", false, nil
		}
		text, wait, err := m.Other(e)
		if wait != nil {
			<-wait // as nclipd does, a moment later
			text, _, err = m.Other(e)
		}
		return text, true, err
	}
	texts := func(clips []platform.Clip) (out []string) {
		for _, c := range clips {
			out = append(out, c.Text)
		}
		return out
	}
	_, got, err := clips(s, []int64{polish, english, link}, popup.PlainText, other)
	want := "[en] Dzień dobry" + platform.LineEnd + "second line" + platform.LineEnd + "[pl] Good morning" + platform.LineEnd + "https://example.com/"
	if err != nil || !reflect.DeepEqual(texts(got), []string{want}) || got[0].Private {
		t.Errorf("Shift+Enter: %q %v", texts(got), err)
	}
	// Enter is the original, whatever the popup translates.
	if _, got, err := clips(s, []int64{polish}, popup.Whole, nil); err != nil || texts(got)[0] != "Dzień dobry" {
		t.Errorf("Enter: %q %v", texts(got), err)
	}
	var note popup.TranslateError
	if _, got, err := clips(s, []int64{english, token}, popup.PlainText, other); !errors.As(err, &note) || got != nil {
		t.Errorf("Shift+Enter with a secret: %q %v", texts(got), err)
	}
	if _, got, err := clips(s, []int64{failing}, popup.PlainText, other); !errors.As(err, &note) || !strings.Contains(note.Note, "not reachable") || got != nil {
		t.Errorf("Shift+Enter where nuts fails: %q %v", texts(got), err)
	}
	for _, g := range given() {
		if strings.Contains(g, "ghp_") || strings.Contains(g, "example.com") {
			t.Errorf("nuts was given %q", g)
		}
	}
}

// nuts off the PATH is still found beside nclipd: Plasma starts nclipd
// without ~/.local/bin on its PATH, where both installers put their programs.
func TestNutsBesideNclipd(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	self := filepath.Join(dir, "nclipd")
	if got := findNuts(self); got != "" {
		t.Fatalf("no nuts anywhere, found %q", got)
	}
	if got := findNuts(""); got != "" {
		t.Fatalf("without nclipd's own path, found %q", got)
	}
	name := "nuts"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := findNuts(self), filepath.Join(dir, name); got != want {
		t.Fatalf("nuts beside nclipd: found %q, want %q", got, want)
	}
}
