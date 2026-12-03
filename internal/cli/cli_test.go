package cli

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// world is a computer for one test: a history folder, a clipboard, a clock
// and a key store that only this "user" can read.
type world struct {
	t       *testing.T
	home    string
	reads   int // how many pictures were read for their text
	now     time.Time
	clip    string
	private bool
	sets    int
	started int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	app.Protect = func(b []byte) ([]byte, error) { return append([]byte("user1:"), b...), nil }
	app.Unprotect = func(b []byte) ([]byte, error) {
		rest, ok := bytes.CutPrefix(b, []byte("user1:"))
		if !ok {
			return nil, errors.New("not this user's")
		}
		return rest, nil
	}
	return &world{t: t, home: filepath.Join(t.TempDir(), "nclip"), now: time.Date(2026, 12, 2, 18, 21, 30, 0, time.Local)}
}

type call struct {
	stdin    *string // nil: a terminal
	terminal bool    // output goes to a terminal
	width    int
	as       string // NCLIP_AS
	noReader bool   // Windows has no text recognition on this computer
}

func (w *world) run(c call, args ...string) (code int, out, errOut string) {
	w.t.Helper()
	var stdout, stderr bytes.Buffer
	env := Env{
		Args: args, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		OutTerminal: c.terminal, Width: c.width, Home: w.home,
		Getenv: func(k string) string {
			if k == "NCLIP_AS" {
				return c.as
			}
			return ""
		},
		Now: func() time.Time { return w.now },
		SetClipboard: func(text string, private bool) error {
			w.clip, w.private = text, private
			w.sets++
			return nil
		},
		Decode:          func(b []byte) string { return string(b) },
		ForegroundTitle: func() string { return "Windows PowerShell" },
		StartWatcher:    func() { w.started++ },
		// A picture of these tests "says" what its file holds behind "says: ".
		ReadText: func(png []byte) (string, error) {
			w.reads++
			if c.noReader {
				return "", app.ErrNoReader
			}
			text, ok := strings.CutPrefix(string(png), "says: ")
			if !ok {
				return "", errors.New("no picture")
			}
			return text, nil
		},
	}
	if c.stdin != nil {
		env.Stdin, env.StdinPiped = strings.NewReader(*c.stdin), true
	}
	code = Run(env)
	w.now = w.now.Add(time.Minute)
	return code, stdout.String(), stderr.String()
}

// ok runs a call that must succeed and returns what it printed.
func (w *world) ok(c call, args ...string) string {
	w.t.Helper()
	code, out, errOut := w.run(c, args...)
	if code != 0 {
		w.t.Fatalf("nclip %q: exit %d, %s", args, code, errOut)
	}
	return out
}

// copy records what the watcher would: a copy from another program.
func (w *world) copy(n store.New) store.Entry {
	w.t.Helper()
	s, err := app.OpenStore(w.home)
	if err != nil {
		w.t.Fatal(err)
	}
	defer s.Close()
	if n.Kind == "" {
		n.Kind = store.Classify(n.Content, n.Secret)
	}
	if n.Copier == "" {
		n.Copier = app.LoadConfig(w.home).Active
	}
	n.At = w.now
	w.now = w.now.Add(time.Minute)
	e, err := s.Add(n)
	if err != nil {
		w.t.Fatal(err)
	}
	return e
}

func pipe(s string) call { return call{stdin: &s} }

func TestPipeStoresWithTagsAndSetsTheClipboard(t *testing.T) {
	w := newWorld(t)
	out := w.ok(pipe("error: disk full\r\n"), `\#error`, "#BuildLog")
	if !strings.HasPrefix(out, "00001  text  2026-12-02 18:21  error: disk full") {
		t.Errorf("printed %q", out)
	}
	if w.clip != "error: disk full" || w.private || w.sets != 1 {
		t.Errorf("clipboard %q, private %v, set %d times", w.clip, w.private, w.sets)
	}
	out = w.ok(call{}, "-vv", "#error")
	if !strings.Contains(out, "#app:nclip #buildlog #error #type:text · Windows PowerShell") {
		t.Errorf("stored as %q", out)
	}
	// Without tags, and with several lines: only the last line ending goes.
	w.ok(pipe("one\ntwo\nthree\n\n"))
	if w.clip != "one\ntwo\nthree\n" {
		t.Errorf("clipboard %q", w.clip)
	}
	if out := w.ok(call{}, "-v"); !strings.HasPrefix(out, "00002  text:3  2026-12-02 18:23  one two three\n00001  text    2026-12-02 18:21  error: disk full\n") {
		t.Errorf("list %q", out)
	}
	if out := w.ok(call{}); out != "one two three\nerror: disk full\n" {
		t.Errorf("the clips alone: %q", out)
	}
	// Blank input with tags is refused; an empty pipe is no input at all.
	if code, _, _ := w.run(pipe(" \r\n"), "#x"); code != 1 || w.sets != 2 {
		t.Errorf("blank input: exit %d", code)
	}
	if out := w.ok(pipe(""), "-v", "#error"); !strings.HasPrefix(out, "00001") || w.sets != 2 {
		t.Errorf("an empty pipe with a tag should search: %q", out)
	}
	if out := w.ok(pipe(""), "-v"); !strings.HasPrefix(out, "00002") {
		t.Errorf("an empty pipe should list: %q", out)
	}
	// Words that are not tags make it a search, whatever is in the pipe.
	if out := w.ok(pipe("ignored"), "-v", "disk"); !strings.HasPrefix(out, "00001") || w.sets != 2 {
		t.Errorf("a word with a full pipe should search: %q", out)
	}
	if code, _, errOut := w.run(pipe("x"), "#app:evil"); code != 1 || !strings.Contains(errOut, "nclip sets #app:") {
		t.Errorf("a reserved tag: exit %d, %q", code, errOut)
	}
	// A text over 1 MB is not stored, and the clipboard is left alone.
	if code, out, errOut := w.run(pipe(strings.Repeat("0123456789abcdef", 1<<16) + "!")); code != 1 || out != "" || !strings.Contains(errOut, "over 1 MB") || w.sets != 2 {
		t.Errorf("a text over 1 MB: exit %d, %q, %q, clipboard set %d times", code, out, errOut, w.sets)
	}
	if out := w.ok(pipe(strings.Repeat("0123456789abcdef", 1<<16))); !strings.HasPrefix(out, "00003  text  ") || w.sets != 3 {
		t.Errorf("a text of 1 MB: %q, clipboard set %d times", out, w.sets)
	}
	// -l and -b ask for an entry: with them nothing is stored, whatever is in the pipe.
	if out := w.ok(pipe("not stored"), "-l", "#error"); out != "error: disk full" || w.sets != 3 {
		t.Errorf("-l with a full pipe: %q, clipboard set %d times", out, w.sets)
	}
}

func TestListAndSearch(t *testing.T) {
	w := newWorld(t)
	w.copy(store.New{Content: "git remote set-url origin\r\ngit@github-neo-clipboard:wjk22/neo-clipboard.git", App: "windowsterminal", Title: "wjk@Ryzen: ~"})
	w.copy(store.New{Content: "package main\n\nimport (\n\t\"fmt\"\n)\n", App: "code", Title: "main.go - Visual Studio Code"})
	w.copy(store.New{Kind: store.Picture, PNG: []byte("png"), Width: 1280, Height: 400, App: "firefox", Title: "Tasks – Roundtable — Mozilla Firefox"})
	w.copy(store.New{Content: "https://www.facebook.com/DirkParkour", App: "firefox", Title: "Dirk"})
	w.copy(store.New{Kind: store.File, Content: "C:\\Users\\wjk\\Downloads\\offer.pdf\nC:\\Users\\wjk\\Downloads\\b.pdf", App: "explorer", Title: "Downloads"})
	w.copy(store.New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a", App: "firefox", Title: "Tokens"})

	want := `00006  secret   2026-12-02 18:26  ghp********4a
00005  file     2026-12-02 18:25  C:\Users\wjk\Downloads\offer.pdf (+1 more)
00004  link     2026-12-02 18:24  https://www.facebook.com/DirkParkour
00003  picture  2026-12-02 18:23  Tasks – Roundtable — Mozilla Firefox · 1280×400
00002  text:5   2026-12-02 18:22  package main import ( "fmt" )
00001  text     2026-12-02 18:21  git remote set-url origin git@github-neo-clipboard:wjk22/neo-clipboard.git
`
	if out := w.ok(call{}, "-v"); out != want {
		t.Errorf("list:\n%s\nwant:\n%s", out, want)
	}
	// Without -v the clips alone: the start of each, and nothing before it.
	clips := `ghp********4a
C:\Users\wjk\Downloads\offer.pdf (+1 more)
https://www.facebook.com/DirkParkour
Tasks – Roundtable — Mozilla Firefox · 1280×400
package main import ( "fmt" )
git remote set-url origin git@github-neo-clipboard:wjk22/neo-clipboard.git
`
	if out := w.ok(call{}); out != clips {
		t.Errorf("the clips alone:\n%s\nwant:\n%s", out, clips)
	}
	if out := w.ok(call{}, "-n", "2", "-v"); strings.Count(out, "\n") != 2 || !strings.HasPrefix(out, "00006") {
		t.Errorf("-n 2: %q", out)
	}
	// -vv, also as -v -v: a second line with who copied it, its tags and its window.
	for _, vv := range [][]string{{"-vv"}, {"-v", "-v"}} {
		if out := w.ok(call{}, append(vv, "0x3", "@!today")...); out != "00003  picture  2026-12-02 18:23  Tasks – Roundtable — Mozilla Firefox · 1280×400\n"+
			"       @"+app.LoadConfig(w.home).Active+" #app:firefox #type:picture · Tasks – Roundtable — Mozilla Firefox\n" {
			t.Errorf("%v: %q", vv, out)
		}
	}
	// A terminal's width cuts the line (59 of its 60 columns are used); a pipe gets 120 columns.
	if out := w.ok(call{terminal: true, width: 60}, "-v", "remote"); out != "00001  text  2026-12-02 18:21  git remote set-url origin g…\n" {
		t.Errorf("at 60 columns: %q", out)
	}
	if out := w.ok(call{terminal: true, width: 30}, "remote"); out != "git remote set-url origin gi…\n" {
		t.Errorf("the clip alone at 30 columns: %q", out)
	}
	for query, first := range map[string]string{
		"remote":                            "00001",
		"visual":                            "00002",
		`\#type:link`:                       "00004",
		`#app:explorer`:                     "00005",
		`\@!today`:                          "00006",
		`\@\!now-1h`:                        "00006",
		"0x2 @!today":                       "00002",
		"@" + app.LoadConfig(w.home).Active: "00006",
		"facebook #app:firefox @!today":     "00004",
		"/p":                                "00003", // the short words for the types
		"/l":                                "00004",
		"/f":                                "00005",
		"/s":                                "00006",
		"/t":                                "00002",
		`\/P`:                               "00003",
		"/t remote":                         "00001", // with every other term
		"/l facebook @!today":               "00004",
		"#app:firefox /p":                   "00003",
	} {
		if out := w.ok(call{}, "-v", query); !strings.HasPrefix(out, first) {
			t.Errorf("%s: %q", query, out)
		}
	}
	// Each short word is its type and no other; two of them never hold
	// together, and a word with a slash that is none of them is a word.
	if out := w.ok(call{}, "-v", "/t"); strings.Count(out, "\n") != 2 || strings.Contains(out, "0000"+"3") {
		t.Errorf("/t: %q", out)
	}
	for _, query := range []string{"/p /l", "/p remote", "/x"} {
		if code, out, errOut := w.run(call{}, query); code != 1 || out != "" || !strings.Contains(errOut, "nothing found") {
			t.Errorf("%s: exit %d, %q, %q", query, code, out, errOut)
		}
	}
	// The newest of a type, whole; and several terms as arguments of their own.
	if out := w.ok(call{}, "-l", "/l") + "|" + w.ok(call{}, "/l", "facebook", `\@!today`); out != "https://www.facebook.com/DirkParkour|https://www.facebook.com/DirkParkour\n" {
		t.Errorf("-l /l, and /l with more terms: %q", out)
	}
	// A short word is a search, also with something piped in: nothing is stored.
	if out := w.ok(pipe("x"), "/f") + w.ok(call{}, "-n", "1"); out != "C:\\Users\\wjk\\Downloads\\offer.pdf (+1 more)\nghp********4a\n" {
		t.Errorf("a short word with a pipe: %q", out)
	}
	if code, out, errOut := w.run(call{}, "@!yesterday"); code != 1 || out != "" || !strings.Contains(errOut, "nothing found") {
		t.Errorf("nothing from yesterday: exit %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := w.run(call{}, "@!now+3x"); code != 2 || !strings.Contains(errOut, "offset") {
		t.Errorf("a bad date: exit %d, %q", code, errOut)
	}
	if code, _, errOut := w.run(call{}, "-x"); code != 2 || !strings.Contains(errOut, "unknown option") {
		t.Errorf("an unknown option: exit %d, %q", code, errOut)
	}
	// A command word is searched for after "--".
	w.copy(store.New{Content: "how to get there"})
	if out := w.ok(call{}, "-v", "--", "get"); !strings.HasPrefix(out, "00007") {
		t.Errorf("-- get: %q", out)
	}
	// Colour only when the terminal takes it.
	var buf bytes.Buffer
	coloured := func(args ...string) string {
		buf.Reset()
		Run(Env{Args: args, Stdout: &buf, Stderr: &buf, Stdin: strings.NewReader(""), OutTerminal: true, Color: true, Width: 100, Home: w.home,
			Getenv: func(string) string { return "" }, Now: func() time.Time { return w.now }})
		return buf.String()
	}
	if out := coloured("-v", "facebook"); !strings.Contains(out, "\x1b[34mlink\x1b[0m") {
		t.Errorf("no colour on a terminal: %q", out)
	}
	// The clip alone has the colour of its type, and a plain text has none.
	if out := coloured("facebook"); out != "\x1b[34mhttps://www.facebook.com/DirkParkour\x1b[0m\n" {
		t.Errorf("a link alone on a terminal: %q", out)
	}
	if out := coloured("remote"); strings.Contains(out, "\x1b") {
		t.Errorf("a text alone on a terminal: %q", out)
	}
	if out := w.ok(call{}, "-v", "facebook") + w.ok(call{}, "facebook"); strings.Contains(out, "\x1b") {
		t.Errorf("colour codes in a pipe: %q", out)
	}
}

func TestGetTagDelete(t *testing.T) {
	w := newWorld(t)
	w.copy(store.New{Content: "first line\nsecond line"})
	pic := w.copy(store.New{Kind: store.Picture, PNG: []byte("\x89PNG picture bytes"), Width: 4, Height: 2})
	w.copy(store.New{Content: "newest"})

	if out := w.ok(call{}, "get", "1"); out != "first line\nsecond line" {
		t.Errorf("get 1: %q", out)
	}
	for _, number := range []string{"00001", "0x1", "0X01", `\0x1`} {
		if out := w.ok(call{terminal: true}, "get", number); out != "first line\nsecond line\n" {
			t.Errorf("get %s at a terminal: %q", number, out)
		}
	}
	if out := w.ok(call{}, "get", "last"); out != "newest" {
		t.Errorf("get last: %q", out)
	}
	// A picture: its bytes into a pipe or file. A terminal gets what is
	// written in it, or its line when nothing is, as here; and with --image
	// where its file is.
	if out := w.ok(call{}, "get", "2"); out != "\x89PNG picture bytes" {
		t.Errorf("get picture: %q", out)
	}
	if out := w.ok(call{}, "get", "--image", "last"); out != "\x89PNG picture bytes" {
		t.Errorf("get --image last: %q", out)
	}
	if out := w.ok(call{terminal: true}, "get", "2"); out != "4×2\n" {
		t.Errorf("get picture at a terminal: %q", out)
	}
	if out := w.ok(call{terminal: true}, "get", "--image", "2"); strings.TrimSpace(out) != filepath.Join(w.home, filepath.FromSlash(pic.File)) {
		t.Errorf("get --image at a terminal: %q", out)
	}
	file := filepath.Join(t.TempDir(), "err.png")
	if out := w.ok(call{terminal: true}, "get", "--image", "last", "-o", file); out != "" {
		t.Errorf("-o printed %q", out)
	}
	if raw, _ := os.ReadFile(file); string(raw) != "\x89PNG picture bytes" {
		t.Errorf("-o wrote %q", raw)
	}
	w.ok(call{}, "get", "1", "-o="+file)
	if raw, _ := os.ReadFile(file); string(raw) != "first line\nsecond line" {
		t.Errorf("-o for a text wrote %q", raw)
	}
	for args, want := range map[string]string{
		"get":                "one entry number",
		"get 1 2":            "one entry number",
		"get zz":             "not an entry number",
		"get 63":             "no entry 00063",
		"get --image 1":      "not a picture",
		"tag 1":              "tag takes",
		"tag 63 #x":          "no entry 00063",
		"untag 1":            "untag takes",
		"untag 63 #x":        "no entry 00063",
		"untag 1 #type:text": "can't be taken off",
		"delete":             "delete takes",
		"delete 63":          "no entry 00063",
	} {
		if code, _, errOut := w.run(call{}, strings.Fields(args)...); code == 0 || !strings.Contains(errOut, want) {
			t.Errorf("nclip %s: exit %d, %q", args, code, errOut)
		}
	}

	out := w.ok(call{}, "tag", "1", `\#invoice`, "#Urgent")
	if !strings.Contains(out, "#invoice #type:text #urgent") {
		t.Errorf("tag printed %q", out)
	}
	if out := w.ok(call{}, "-v", "#invoice"); !strings.HasPrefix(out, "00001") {
		t.Errorf("#invoice finds %q", out)
	}
	// A tag comes off again, and the entry is no longer found by it.
	out = w.ok(call{}, "untag", "1", `\#Invoice`)
	if !strings.Contains(out, " #type:text #urgent") || strings.Contains(out, "invoice") {
		t.Errorf("untag printed %q", out)
	}
	if code, _, _ := w.run(call{}, "#invoice"); code != 1 {
		t.Errorf("#invoice still finds something: exit %d", code)
	}

	if out := w.ok(call{}, "delete", "2", "0x3"); out != "deleted 00002\ndeleted 00003\n" {
		t.Errorf("delete printed %q", out)
	}
	if _, err := os.Stat(filepath.Join(w.home, filepath.FromSlash(pic.File))); !os.IsNotExist(err) {
		t.Error("the picture file of a deleted entry is still there")
	}
	if out := w.ok(call{}); strings.Count(out, "\n") != 1 {
		t.Errorf("after deleting: %q", out)
	}
	if code, _, errOut := w.run(call{}, "get", "--image", "last"); code != 1 || !strings.Contains(errOut, "no picture") {
		t.Errorf("no picture left: exit %d, %q", code, errOut)
	}
}

func TestWhoCopied(t *testing.T) {
	w := newWorld(t)
	os.MkdirAll(w.home, 0o700)
	os.WriteFile(filepath.Join(w.home, "config.json"), []byte(`{"personas": ["Wojtek-Private", "wojtek-work"], "active": "wojtek-work"}`), 0o600)
	w.ok(pipe("mine"))
	w.ok(call{stdin: ptr("from kowalski"), as: "Kowalski"})
	w.ok(pipe("from private"), "--as", "@private", "#note")
	w.ok(call{stdin: ptr("--as wins"), as: "kowalski"}, "--as=doc")
	w.copy(store.New{Content: "private life", Copier: "wojtek-private"})

	for query, want := range map[string]string{
		"@wojtek":         "00005 00001",
		"@wojtek-work":    "00001",
		"@wojtek-private": "00005",
		"@kowalski":       "00002",
		"@private":        "00003",
		"@doc":            "00004",
	} {
		out := w.ok(call{}, "-v", query)
		var got []string
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			got = append(got, line[:5])
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s found %v, want %s", query, got, want)
		}
	}
	if out := w.ok(call{}, "-vv", "@kowalski"); !strings.Contains(out, "@kowalski #app:nclip") {
		t.Errorf("entry 2: %q", out)
	}
	if code, _, errOut := w.run(call{}, "--as", "two words"); code != 2 || !strings.Contains(errOut, "not a name") {
		t.Errorf("--as with a space: exit %d, %q", code, errOut)
	}
	if code, _, errOut := w.run(call{as: "two words"}); code != 2 || !strings.Contains(errOut, "not a name") {
		t.Errorf("NCLIP_AS with a space: exit %d, %q", code, errOut)
	}
}

func ptr(s string) *string { return &s }

// Several tags in one quoted argument count each, as in a search.
func TestPipeWithTagsInOneArgument(t *testing.T) {
	w := newWorld(t)
	w.ok(pipe("quoted"), "#one #two", `\#three`)
	if out := w.ok(call{}, "-vv", "#one", "#two", "#three"); !strings.Contains(out, "quoted") || w.clip != "quoted" || w.sets != 1 {
		t.Errorf("stored as %q, clipboard %q, set %d times", out, w.clip, w.sets)
	}
	// A word among them still makes it a search.
	if code, out, _ := w.run(pipe("not stored"), "-v", "#one quoted"); code != 0 || !strings.Contains(out, "00001") || w.sets != 1 {
		t.Errorf("a word among the tags: exit %d, %q, clipboard set %d times", code, out, w.sets)
	}
}

// A secret that comes through the pipe goes onto the clipboard as a private
// copy, however it became a secret.
func TestPipedSecretIsAPrivateCopy(t *testing.T) {
	w := newWorld(t)
	token := "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"
	w.ok(pipe(token)) // nclip takes it for one
	if w.clip != token || !w.private {
		t.Errorf("a token: clipboard private %v", w.private)
	}
	w.ok(pipe("not a secret"))
	if w.private {
		t.Error("plain text went out as a private copy")
	}
	w.ok(pipe("the alarm code is 4711"), "#secret") // tagged by hand
	if !w.private {
		t.Error("text piped in with #secret went out as an ordinary copy")
	}
	w.ok(pipe("not a secret"))
	w.ok(pipe("the alarm code is 4711")) // its tags follow the content
	if !w.private {
		t.Error("text that was tagged #secret before went out as an ordinary copy")
	}
}

func TestSecretsForPeopleAndAIs(t *testing.T) {
	w := newWorld(t)
	token := "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"
	w.copy(store.New{Content: token, App: "firefox", Title: "Tokens"})                              // 1
	w.copy(store.New{Content: "Xy7$kq", Secret: true, App: "bitwarden", Title: "Bitwarden"})        // 2: short, marked by the password manager
	w.copy(store.New{Content: "the invoice", App: "word"})                                          // 3
	w.copy(store.New{Kind: store.Picture, PNG: []byte("bank"), Width: 9, Height: 9, Title: "Bank"}) // 4
	w.ok(call{}, "tag", "4", "#secret")

	// A person sees a secret masked: its first three characters, eight
	// stars and its last two, a short one as the stars alone; and whole
	// with --reveal.
	if out := w.ok(call{}); out != "Bank · 9×9\nthe invoice\n********\nghp********4a\n" {
		t.Errorf("a person's clips: %q", out)
	}
	out := w.ok(call{}, "-v")
	if !strings.Contains(out, "00001  secret   2026-12-02 18:21  ghp********4a\n") || !strings.Contains(out, "00002  secret   2026-12-02 18:22  ********\n") || strings.Contains(out, token) || strings.Contains(out, "ghp_") {
		t.Errorf("a person's list: %q", out)
	}
	if out := w.ok(call{}, "get", "1"); out != "ghp********4a" {
		t.Errorf("get 1: %q", out)
	}
	if out := w.ok(call{}, "get", "--reveal", "1"); out != token {
		t.Errorf("get --reveal 1: %q", out)
	}
	if out := w.ok(call{}, "#secret"); strings.Count(out, "\n") != 3 {
		t.Errorf("#secret for a person: %q", out)
	}

	// A secret picture has no masked form: it is given with --reveal only.
	shot := filepath.Join(t.TempDir(), "shot.png")
	for _, args := range [][]string{{"get", "4"}, {"get", "--image", "last"}, {"get", "4", "-o", shot}} {
		code, out, errOut := w.run(call{}, args...)
		if _, err := os.Stat(shot); code != 1 || out != "" || !strings.Contains(errOut, "secret picture") || err == nil {
			t.Errorf("%v on a secret picture: exit %d, %q, %q, file %v", args, code, out, errOut, err)
		}
	}
	if out := w.ok(call{}, "get", "--reveal", "4"); out != "bank" {
		t.Errorf("get --reveal on a secret picture: %q", out)
	}
	if out := w.ok(call{terminal: true}, "get", "--reveal", "--image", "4"); !strings.HasSuffix(strings.TrimSpace(out), ".png") {
		t.Errorf("get --reveal --image on a secret picture, on a terminal: %q", out)
	}
	// -b gives a secret as it is with --reveal, and not at all without.
	for _, number := range []string{"0x1", "0x4"} {
		if code, out, errOut := w.run(call{}, "-b", number); code != 1 || out != "" || !strings.Contains(errOut, "--reveal gives it") {
			t.Errorf("-b %s on a secret: exit %d, %q, %q", number, code, out, errOut)
		}
	}
	if out := w.ok(call{}, "-b", "--reveal", "0x1") + "|" + w.ok(call{}, "-b", "--reveal", "0x4"); out != token+"|bank" {
		t.Errorf("-b --reveal on secrets: %q", out)
	}

	// For an AI they are not there: not in the list, not in a search, not by
	// number, not with --reveal, and not as "last".
	ai := call{as: "kowalski"}
	if out := w.ok(ai, "-v") + w.ok(ai); out != "00003  text  2026-12-02 18:23  the invoice\nthe invoice\n" {
		t.Errorf("an AI's list: %q", out)
	}
	for _, query := range []string{"#secret", "#type:secret", "/s", "/p", "bitwarden", "tokens", "0x1 0x2 0x4", "#type:picture", "bank"} {
		if code, out, _ := w.run(ai, query); code != 1 || out != "" {
			t.Errorf("an AI searching %s: exit %d, %q", query, code, out)
		}
	}
	for _, args := range [][]string{{"get", "1"}, {"get", "--reveal", "1"}, {"get", "2"}, {"get", "4"}, {"get", "4", "-o", filepath.Join(t.TempDir(), "x.png")},
		{"get", "--text", "4"}, {"get", "--text", "--reveal", "4"}, {"get", "--text", "1"},
		{"0x1"}, {"--reveal", "0x2"}, {"0x4"}, {"-b", "0x1"}, {"-b", "--reveal", "0x4"},
		{"tag", "1", "#mine"}, {"untag", "1", "#secret"}, {"untag", "4", "#secret"}, {"delete", "1"}, {"delete", "4"}} {
		code, out, errOut := w.run(ai, args...)
		if code != 1 || out != "" || !strings.Contains(errOut, "is secret") || strings.Contains(errOut, "ghp_") {
			t.Errorf("an AI running %v: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if code, _, errOut := w.run(ai, "get", "--image", "last"); code != 1 || !strings.Contains(errOut, "no picture") {
		t.Errorf("an AI's newest picture: exit %d, %q", code, errOut)
	}
	if code, out, errOut := w.run(ai, "get", "--text", "last"); code != 1 || out != "" || !strings.Contains(errOut, "no picture") || w.reads != 0 {
		t.Errorf("an AI's newest picture's text: exit %d, %q, %q, %d read", code, out, errOut, w.reads)
	}
	if out := w.ok(ai, "get", "last") + "|" + w.ok(ai, "-l") + "|" + w.ok(ai, "-l", "-b"); out != "the invoice|the invoice|the invoice" {
		t.Errorf("an AI's newest entry: %q", out)
	}
	// The one before the newest: for a person a secret, masked; for an AI
	// there is none, and a search with -l finds no secret either.
	if out := w.ok(call{}, "-l", "3"); out != "********" {
		t.Errorf("a person's -l 3: %q", out)
	}
	for _, args := range [][]string{{"-l", "2"}, {"-l", "tokens"}, {"-l", "#secret"}, {"-l", "/s"}, {"-l", "--image"}} {
		if code, out, _ := w.run(ai, args...); code != 1 || out != "" {
			t.Errorf("an AI running %v: exit %d, %q", args, code, out)
		}
	}
	if out := w.ok(call{}, "-v"); strings.Count(out, "\n") != 4 || strings.Count(out, "#") != 0 {
		t.Errorf("an AI's delete went through: %q", out)
	}
	if out := w.ok(call{}, "-vv"); strings.Count(out, "#secret") != 3 {
		t.Errorf("an AI's untag went through: %q", out)
	}
	// An AI may mark an entry secret; then it is gone for it too.
	w.ok(ai, "tag", "3", "#secret")
	if out := w.ok(ai); out != "" {
		t.Errorf("after tagging, an AI still sees %q", out)
	}
	// What an AI pipes in and nclip takes for a secret is stored, and hidden.
	out = w.ok(call{stdin: ptr(token), as: "kowalski"})
	if out != "00005  secret  2026-12-02 "+w.now.Add(-time.Minute).Format("15:04")+"  (hidden from AIs)\n" {
		t.Errorf("an AI storing a token: %q", out)
	}
	// The recovery words open everything, so they are not for AIs either,
	// from a file as little as typed, and into a file as little as printed.
	words := filepath.Join(t.TempDir(), "words.txt")
	for _, args := range [][]string{{"recovery"}, {"restore"}, {"recovery", "-o", words}, {"recovery", "--copy"}, {"restore", "-i", words}} {
		if code, out, errOut := w.run(ai, args...); code != 1 || out != "" || !strings.Contains(errOut, "not for AIs") {
			t.Errorf("an AI running %v: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if _, err := os.Stat(words); err == nil {
		t.Error("an AI got the recovery words into a file")
	}

	// What is in the trash does not exist for an AI: not in its list, not
	// in a search, not by its number, not as the newest, and there is no
	// trash for it to look into or to empty. A secret there is as little
	// there as anywhere.
	w.copy(store.New{Content: "thrown away", App: "word"})    // 6
	w.copy(store.New{Content: "the newest one", App: "word"}) // 7
	w.trash(6, 7, 1)
	if out := w.ok(ai, "-v"); out != "" {
		t.Errorf("an AI's list with the trash full: %q", out)
	}
	w.copy(store.New{Content: "still here", App: "word"}) // 8
	if out := w.ok(ai) + "|" + w.ok(ai, "-l") + "|" + w.ok(ai, "get", "last"); out != "still here\n|still here|still here" {
		t.Errorf("an AI's list and newest entry: %q", out)
	}
	for _, query := range []string{"thrown", "newest", "#app:word thrown", "0x6", "0x6 0x7", "@wojtek thrown"} {
		if code, out, errOut := w.run(ai, query); code != 1 || out != "" || strings.Contains(errOut, "trash") {
			t.Errorf("an AI searching %s: exit %d, %q, %q", query, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"get", "6"}, {"0x7"}, {"-b", "0x6"}, {"tag", "6", "#mine"}, {"untag", "6", "#mine"}, {"delete", "6"}, {"get", "1"}, {"-l", "2"}, {"-l", "thrown"}} {
		code, out, errOut := w.run(ai, args...)
		if code != 1 || out != "" || strings.Contains(errOut, "trash") || strings.Contains(errOut, "secret") {
			t.Errorf("an AI running %v: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"--trash"}, {"--trash", "thrown"}, {"--trash", "0x6"}, {"--trash", "-l"}, {"--trash", "get", "6"}, {"--trash", "delete", "6"}, {"-gc"}, {"-gc", "7"}, {"--trash", "-v", "#secret"}, {"/trash"}, {"/trash", "/t"}} {
		code, out, errOut := w.run(ai, args...)
		if code != 1 || out != "" || !strings.Contains(errOut, "not for AIs") {
			t.Errorf("an AI running %v: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if out := w.ok(call{}, "--trash", "-v"); strings.Count(out, "\n") != 3 {
		t.Errorf("an AI's -gc or delete went through: %q", out)
	}
}

// Nothing tells how large a masked secret is: the stars are eight, and the
// list has no line count and no count of files for it.
func TestAMaskedSecretHasNoSize(t *testing.T) {
	w := newWorld(t)
	key := "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkq\n", 146) + "-----END PRIVATE KEY-----"
	w.copy(store.New{Content: key})                                                                   // 1: 148 lines, found to be a secret
	w.copy(store.New{Content: "line one\nline two\nline three\nline four"})                           // 2: tagged by hand below
	w.copy(store.New{Kind: store.File, Content: "C:\\keys\\a.pem\nC:\\keys\\b.pem\nC:\\keys\\c.pem"}) // 3: files, tagged by hand
	w.copy(store.New{Content: "one\ntwo\nthree"})                                                     // 4: no secret
	w.ok(call{}, "tag", "2", "#secret")
	w.ok(call{}, "tag", "3", "#secret")
	want := `00004  text:3  2026-12-02 18:24  one two three
00003  file    2026-12-02 18:23  C:\********em
00002  text    2026-12-02 18:22  lin********ur
00001  secret  2026-12-02 18:21  ---********--
`
	if out := w.ok(call{}, "-v"); out != want {
		t.Errorf("-v:\n%s\nwant:\n%s", out, want)
	}
	out := w.ok(call{}, "-vv")
	for _, told := range []string{":148", ":4", "more)", "a.pem", "line one"} {
		if strings.Contains(out, told) {
			t.Errorf("-vv tells %q of a masked secret:\n%s", told, out)
		}
	}
	if !strings.Contains(out, "text:3") {
		t.Errorf("-vv has no line count for a text that is no secret:\n%s", out)
	}
	if out := w.ok(call{}); out != "one two three\nC:\\********em\nlin********ur\n---********--\n" {
		t.Errorf("the clips alone: %q", out)
	}
	if out := w.ok(call{}, "0x1") + "|" + w.ok(call{}, "get", "3") + "|" + w.ok(call{}, "-l", "#secret"); out != "---********--|C:\\********em|C:\\********em" {
		t.Errorf("one masked secret whole: %q", out)
	}
	if out := w.ok(call{}, "--reveal", "0x1"); out != key {
		t.Errorf("--reveal: %d characters", len(out))
	}
}

// trash moves entries to the trash, as Del in the popup does.
func (w *world) trash(ids ...int64) {
	w.t.Helper()
	s, err := app.OpenStore(w.home)
	if err != nil {
		w.t.Fatal(err)
	}
	defer s.Close()
	for _, id := range ids {
		if err := s.Trash(id); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestTrash(t *testing.T) {
	w := newWorld(t)
	w.copy(store.New{Content: "Rechnung behalten"})                                                           // 1
	w.copy(store.New{Content: "Rechnung wegwerfen", Tags: []string{"old"}})                                   // 2
	w.copy(store.New{Kind: store.Picture, PNG: []byte("says: Rechnung"), Width: 9, Height: 9, Title: "Scan"}) // 3
	w.copy(store.New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"})                               // 4
	w.trash(2, 3, 4)
	// The list and every search leave out what is in the trash.
	if out := w.ok(call{}, "-v"); out != "00001  text  2026-12-02 18:21  Rechnung behalten\n" {
		t.Errorf("the list: %q", out)
	}
	if out := w.ok(call{}, "rechnung") + w.ok(call{}, "-l"); out != "Rechnung behalten\nRechnung behalten" {
		t.Errorf("a search and the newest: %q", out)
	}
	for _, query := range []string{"#old", "wegwerfen", "#type:picture", "#trash", "#secret"} {
		if code, out, _ := w.run(call{}, query); code != 1 || out != "" {
			t.Errorf("searching %s: exit %d, %q", query, code, out)
		}
	}
	// By its number an entry in the trash is not given, and says where it is.
	for _, args := range [][]string{{"0x2"}, {"get", "2"}, {"tag", "2", "#x"}, {"untag", "2", "#old"}, {"delete", "2"}, {"-b", "0x3"}} {
		if code, out, errOut := w.run(call{}, args...); code != 1 || out != "" || !strings.Contains(errOut, "is in the trash") {
			t.Errorf("%v on an entry in the trash: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	// --trash lists the trash, and looks there with everything else: a search,
	// a number, the newest, the tags. The tag of the trash is not shown.
	out := w.ok(call{}, "--trash", "-vv")
	if w.ok(call{}, "/trash", "-vv") != out {
		t.Error("/trash, the popup's word, is not --trash")
	}
	// -t is no option any more, and no word either: /t is the texts.
	if code, _, errOut := w.run(call{}, "-t"); code != 2 || !strings.Contains(errOut, "unknown option -t") {
		t.Errorf("-t: exit %d, %q", code, errOut)
	}
	if got := w.ok(call{}, "/t"); got != "Rechnung behalten\n" {
		t.Errorf("/t beside a trash: %q", got)
	}
	if got := w.ok(call{}, "--trash", "/p") + w.ok(call{}, "--trash", "/t", "wegwerfen"); got != "Scan · 9×9\nRechnung wegwerfen\n" {
		t.Errorf("the types in the trash: %q", got)
	}
	if strings.Count(out, "\n") != 6 || !strings.Contains(out, "00004  secret   2026-12-02 18:24  ghp********4a") || !strings.Contains(out, "00002  text     2026-12-02 18:22  Rechnung wegwerfen\n") || !strings.Contains(out, " #old #type:text\n") || strings.Contains(out, "trash") {
		t.Errorf("nclip --trash -vv: %q", out)
	}
	if out := w.ok(call{}, "--trash"); out != "ghp********4a\nScan · 9×9\nRechnung wegwerfen\n" {
		t.Errorf("nclip -t: %q", out)
	}
	// -t never stores: with something in the pipe it lists the trash all
	// the same, as it does where nclip is started without a terminal.
	if out := w.ok(pipe("x"), "--trash"); out != "ghp********4a\nScan · 9×9\nRechnung wegwerfen\n" {
		t.Errorf("echo x | nclip -t: %q", out)
	}
	if out := w.ok(pipe("x"), "--trash", "#old"); out != "Rechnung wegwerfen\n" {
		t.Errorf("echo x | nclip -t #old: %q", out)
	}
	if out := w.ok(call{}, "-v") + w.ok(call{}, "--trash", "-v"); strings.Count(out, "\n") != 4 || strings.Contains(out, "  x\n") {
		t.Errorf("after a pipe into nclip -t: %q", out)
	}
	if out := w.ok(call{}, "--trash", "wegwerfen") + w.ok(call{}, "--trash", "0x2") + "|" + w.ok(call{}, "--trash", "-l", "--text") + "|" + w.ok(call{}, "--trash", "get", "--reveal", "4"); out != "Rechnung wegwerfen\nRechnung wegwerfen|Rechnung|ghp_"+"16C7e42F292c6912E7710c838347Ae178B4a" {
		t.Errorf("looking into the trash: %q", out)
	}
	if code, _, errOut := w.run(call{}, "--trash", "0x1"); code != 1 || !strings.Contains(errOut, "not in the trash") {
		t.Errorf("-t on an entry of the history: exit %d, %q", code, errOut)
	}
	if code, _, errOut := w.run(call{}, "--trash", "behalten"); code != 1 || !strings.Contains(errOut, "nothing found") {
		t.Errorf("-t with a search for what is not there: exit %d, %q", code, errOut)
	}
	if out := w.ok(call{}, "--trash", "tag", "2", "#later"); !strings.Contains(out, "#later") || strings.Contains(out, "trash") {
		t.Errorf("tagging in the trash: %q", out)
	}
	if code, _, errOut := w.run(call{}, "tag", "1", "#trash"); code != 1 || !strings.Contains(errOut, "nclip's own") {
		t.Errorf("giving #trash by its name: exit %d, %q", code, errOut)
	}
	// A new copy of what was thrown away is a new entry, with the tags the
	// content has, and not in the trash.
	w.ok(pipe("Rechnung wegwerfen"))
	if out := w.ok(call{}, "-vv", "wegwerfen"); !strings.HasPrefix(out, "00005") || !strings.Contains(out, "#later #old") || strings.Contains(out, "trash") {
		t.Errorf("a new copy of what is in the trash: %q", out)
	}

	// -gc 7 deletes for good what has been in the trash for more than seven
	// days, and -gc all of it, pictures' files included.
	s, err := app.OpenStore(w.home)
	if err != nil {
		t.Fatal(err)
	}
	shot, _ := s.Get(3)
	file := s.Path(shot)
	s.Close()
	w.now = time.Now() // the trash counts by the real clock
	if out := w.ok(call{}, "-gc", "7"); out != "nothing has been in the trash for more than 7 days\n" {
		t.Errorf("-gc 7 on a fresh trash: %q", out)
	}
	w.now = time.Now().AddDate(0, 0, 8)
	if out := w.ok(call{}, "-gc", "30"); out != "nothing has been in the trash for more than 30 days\n" {
		t.Errorf("-gc 30 eight days later: %q", out)
	}
	if out := w.ok(call{}, "-gc", "7"); out != "deleted 3 entries from the trash\n" {
		t.Errorf("-gc 7 eight days later: %q", out)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the picture's file after -gc: %v", err)
	}
	w.now = time.Now()
	w.trash(1)
	if out := w.ok(call{}, "-gc", "7") + w.ok(call{}, "--trash"); out != "nothing has been in the trash for more than 7 days\nRechnung behalten\n" {
		t.Errorf("the trash after -gc 7 and one more entry: %q", out)
	}
	if out := w.ok(call{}, "-gc"); out != "deleted 1 entry from the trash\n" {
		t.Errorf("-gc: %q", out)
	}
	if out := w.ok(call{}, "-gc") + w.ok(call{}, "-gc=30") + w.ok(call{}, "--trash"); out != "the trash is empty\nnothing has been in the trash for more than 30 days\n" {
		t.Errorf("-gc on an empty trash: %q", out)
	}
	if code, _, errOut := w.run(call{}, "--trash", "-l"); code != 1 || !strings.Contains(errOut, "the trash is empty") {
		t.Errorf("-t -l on an empty trash: exit %d, %q", code, errOut)
	}
	if out := w.ok(call{}); out != "Rechnung wegwerfen\n" {
		t.Errorf("the history after the trash was emptied: %q", out)
	}
	for _, args := range [][]string{{"-gc", "soon"}, {"-gc", "7", "rechnung"}, {"-gc=x"}} {
		if code, _, errOut := w.run(call{}, args...); code != 2 || errOut == "" {
			t.Errorf("%v: exit %d, %q", args, code, errOut)
		}
	}
	if out := w.ok(call{}); out != "Rechnung wegwerfen\n" {
		t.Errorf("the history after a -gc that was refused: %q", out)
	}
}

func TestConfigCommand(t *testing.T) {
	w := newWorld(t)
	var edited []string
	run := func(as string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		code := Run(Env{Args: []string{"config"}, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr, Home: w.home,
			Getenv: func(k string) string {
				if k == "NCLIP_AS" {
					return as
				}
				return ""
			}, Now: time.Now, Edit: func(path string) error { edited = append(edited, path); return nil }})
		return code, stdout.String(), stderr.String()
	}
	file := filepath.Join(w.home, "config.json")
	// It writes the file as it stands if there is none, says where it is
	// and opens it.
	if code, out, errOut := run(""); code != 0 || out != file+"\n" || errOut != "" || !reflect.DeepEqual(edited, []string{file}) {
		t.Fatalf("nclip config: exit %d, %q, %q, opened %v", code, out, errOut, edited)
	}
	raw, _ := os.ReadFile(file)
	for _, part := range []string{`"personas"`, `"active"`, `"hotkey": "Ctrl+` + "`" + `"`, `"ignore": []`, `"keep_days": 0`} {
		if !strings.Contains(string(raw), part) {
			t.Errorf("config.json has no %s:\n%s", part, raw)
		}
	}
	// An AI is told where it is; nothing opens on the user's screen.
	if code, out, _ := run("kowalski"); code != 0 || out != file+"\n" || len(edited) != 1 {
		t.Errorf("an AI's nclip config: exit %d, %q, opened %v", code, out, edited)
	}
	// What a person wrote into it is read as they meant it.
	os.WriteFile(file, []byte(`{"personas": ["Wojtek"], "ignore": ["KeePassXC.exe", "#app:1password"], "keep_days": -3}`), 0o600)
	if c := app.LoadConfig(w.home); !reflect.DeepEqual(c.Ignore, []string{"keepassxc", "1password"}) || c.KeepDays != 0 || c.Active != "wojtek" {
		t.Errorf("a config written by hand: %+v", c)
	}
	if code, _, errOut := w.run(call{}, "config", "more"); code != 2 || errOut == "" {
		t.Errorf("config with a word: exit %d, %q", code, errOut)
	}
}

func TestRecoveryWordsInAFile(t *testing.T) {
	w := newWorld(t)
	w.ok(pipe("remember me"), "#keep")
	words := strings.Fields(w.ok(call{}, "recovery"))
	dir := t.TempDir()
	// nclip recovery > file is what recovery prints; -o writes the same,
	// for the user alone, and says what the file is.
	file := filepath.Join(dir, "neo-clipboard-recovery.txt")
	out := w.ok(call{}, "recovery", "-o", file)
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != w.ok(call{}, "recovery") || strings.Contains(out, words[0]+" ") || !strings.Contains(out, "plain text") {
		t.Fatalf("recovery -o: %q, %v, said %q", raw, err, out)
	}
	if info, _ := os.Stat(file); info.Mode().Perm()&0o077 != 0 {
		t.Errorf("the file with the words is readable by others: %v", info.Mode())
	}
	keyFile := filepath.Join(w.home, "key")
	lose := func() {
		t.Helper()
		if err := os.Remove(keyFile); err != nil {
			t.Fatal(err)
		}
	}
	back := func(how string) {
		t.Helper()
		if out := w.ok(call{}, "#keep"); !strings.Contains(out, "remember me") {
			t.Errorf("after restore %s: %q", how, out)
		}
	}
	utf16 := func(text string, bom, big bool) string {
		var b []byte
		if bom && big {
			b = append(b, 0xFE, 0xFF)
		} else if bom {
			b = append(b, 0xFF, 0xFE)
		}
		for _, c := range []byte(text) {
			if big {
				b = append(b, 0, c)
			} else {
				b = append(b, c, 0)
			}
		}
		return string(b)
	}
	lines := string(raw)
	// Restore reads the words forgivingly, from a file through < or a pipe.
	for how, input := range map[string]string{
		"as recovery wrote them":            lines,
		"with the line ends of Windows":     strings.ReplaceAll(lines, "\n", "\r\n"),
		"with a byte order mark":            "\xEF\xBB\xBF" + lines,
		"as PowerShell 5 writes with >":     utf16(strings.ReplaceAll(lines, "\n", "\r\n"), true, false),
		"in UTF-16 without a mark":          utf16(lines, false, false),
		"in UTF-16 the other way round":     utf16(lines, true, true),
		"in capitals, one word to a line":   strings.ToUpper(strings.Join(words, "\n")),
		"with tabs, spaces and empty lines": "\n\n  " + strings.Join(words[:7], "\t ") + " \r\n\r\n" + strings.Join(words[7:], "   ") + "\n\n",
		"numbered, as some write them down": func() string {
			out := ""
			for i, word := range words {
				out += fmt.Sprintf("%d. %s\n", i+1, word)
			}
			return out
		}(),
	} {
		lose()
		if code, out, errOut := w.run(pipe(input), "restore"); code != 0 || !strings.Contains(out, "opens again") {
			t.Fatalf("restore %s: exit %d, %q, %q", how, code, out, errOut)
		}
		back(how)
	}
	// And with -i, as from PowerShell, which has no <.
	for how, content := range map[string]string{"-i": lines, "-i and a UTF-16 file": utf16(strings.ReplaceAll(lines, "\n", "\r\n"), true, false)} {
		os.WriteFile(file, []byte(content), 0o600)
		lose()
		if code, out, errOut := w.run(call{}, "restore", "-i", file); code != 0 || !strings.Contains(out, "opens again") {
			t.Fatalf("restore %s: exit %d, %q, %q", how, code, out, errOut)
		}
		back("with " + how)
	}
	// A file with one wrong word changes nothing, and says so in one line;
	// so does a file that is none, and one that is not there.
	wrong := append([]string{}, words...)
	wrong[11] = "zoo"
	if wrong[11] == words[11] {
		wrong[11] = "zone"
	}
	notAWord := append([]string{}, words...)
	notAWord[3] = "nclip"
	lose()
	for how, input := range map[string]string{
		"one wrong word":      strings.Join(wrong, " "),
		"a word off the list": strings.Join(notAWord, " "),
		"a word too few":      strings.Join(words[1:], " "),
		"a word too many":     strings.Join(words, " ") + " zoo",
		"something else":      "Dear Wojtek,\nhere is the offer.\n",
		"nothing":             "",
	} {
		os.WriteFile(file, []byte(input), 0o600)
		for _, c := range []struct {
			call call
			args []string
		}{{pipe(input), []string{"restore"}}, {call{}, []string{"restore", "-i", file}}} {
			code, out, errOut := w.run(c.call, c.args...)
			if code != 1 || out != "" || strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, "nothing was changed") {
				t.Errorf("restore %v with %s: exit %d, %q, %q", c.args, how, code, out, errOut)
			}
			if _, err := os.Stat(keyFile); err == nil {
				t.Fatalf("restore with %s left a key", how)
			}
		}
	}
	if code, _, errOut := w.run(call{}, "restore", "-i", filepath.Join(dir, "missing.txt")); code != 1 || strings.Count(errOut, "\n") != 1 {
		t.Errorf("restore -i with no such file: exit %d, %q", code, errOut)
	}
	if w.started != 11 {
		t.Errorf("the watcher was started %d times, once for every restore that worked", w.started)
	}
	// -i is restore's alone.
	os.WriteFile(file, []byte(lines), 0o600)
	if code, _, errOut := w.run(call{}, "-i", file); code != 2 || !strings.Contains(errOut, "restore") {
		t.Errorf("-i without restore: exit %d, %q", code, errOut)
	}
	if code, out, _ := w.run(call{}, "restore", "-i", file); code != 0 || !strings.Contains(out, "opens again") {
		t.Errorf("the right words at last: exit %d, %q", code, out)
	}
	back("at last")
}

func TestRecoveryAndRestore(t *testing.T) {
	w := newWorld(t)
	w.ok(pipe("remember me"), "#keep")
	out := w.ok(call{}, "recovery")
	words := strings.Fields(out)
	if len(words) != 24 || strings.Count(out, "\n") != 4 {
		t.Fatalf("recovery printed %q", out)
	}
	if w.sets != 1 {
		t.Error("recovery touched the clipboard")
	}
	out = w.ok(call{}, "recovery", "--copy")
	if w.clip != strings.Join(words, " ") || !w.private || strings.Contains(out, words[0]+" "+words[1]) {
		t.Errorf("recovery --copy: clipboard %q, private %v, printed %q", w.clip, w.private, out)
	}
	if out := w.ok(call{}); strings.Count(out, "\n") != 1 {
		t.Errorf("the recovery words went into the history: %q", out)
	}

	// The key is gone, as after a new Windows installation.
	keyFile := filepath.Join(w.home, "key")
	if err := os.Remove(keyFile); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{}, {"keep"}, {"get", "1"}, {"recovery"}} {
		if code, out, errOut := w.run(call{}, args...); code != 1 || out != "" || !strings.Contains(errOut, "is locked: its key is missing") || !strings.Contains(errOut, "nclip restore") {
			t.Errorf("nclip %v without the key: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if code, _, _ := w.run(pipe("new copy")); code != 1 {
		t.Error("a copy was stored without the key")
	}
	if _, err := os.Stat(keyFile); err == nil {
		t.Fatal("a new key was made over a locked history")
	}

	// Wrong words change nothing.
	other := strings.Fields(strings.Repeat("abandon ", 23) + "art")
	for input, want := range map[string]string{
		strings.Join(other, " "):                                              "another history",
		strings.Join(words[:23], " "):                                         "23 words",
		strings.Join(words[:23], " ") + " nclip":                              "not on the list",
		strings.Join(append(append([]string{}, words[1:]...), words[0]), " "): "", // rotated: checksum or wrong key
	} {
		code, _, errOut := w.run(pipe(input), "restore")
		if code != 1 || !strings.Contains(errOut, want) {
			t.Errorf("restore with %q…: exit %d, %q", input[:20], code, errOut)
		}
		if _, err := os.Stat(keyFile); err == nil {
			t.Fatal("wrong words left a key")
		}
	}
	if code, _, errOut := w.run(call{}, "restore", "abandon"); code != 2 || !strings.Contains(errOut, "shell's history") {
		t.Errorf("words as arguments: exit %d, %q", code, errOut)
	}

	// The right words, typed over several lines at a terminal.
	typed := strings.ToUpper(strings.Join(words[:10], " ")) + "\n  " + strings.Join(words[10:], "  ") + "\n"
	var stdout, stderr bytes.Buffer
	code := Run(Env{Args: []string{"restore"}, Stdin: strings.NewReader(typed), Stdout: &stdout, Stderr: &stderr, Home: w.home,
		Getenv: func(string) string { return "" }, Now: time.Now, StartWatcher: func() { w.started++ }})
	if code != 0 || !strings.Contains(stdout.String(), "opens again") || !strings.Contains(stderr.String(), "24 recovery words") || w.started != 1 {
		t.Fatalf("restore: exit %d, %q, %q, watcher started %d times", code, stdout.String(), stderr.String(), w.started)
	}
	if out := w.ok(call{}, "#keep"); !strings.Contains(out, "remember me") {
		t.Errorf("after restore: %q", out)
	}
	if out := w.ok(call{}, "recovery"); strings.Join(strings.Fields(out), " ") != strings.Join(words, " ") {
		t.Errorf("the words changed: %q", out)
	}

	// A key made for another login is as good as none.
	os.WriteFile(keyFile, []byte("user2:0123456789abcdef0123456789abcdef"), 0o600)
	if code, _, errOut := w.run(call{}); code != 1 || !strings.Contains(errOut, "another login or another computer") {
		t.Errorf("another user's key: exit %d, %q", code, errOut)
	}
	w.ok(pipe(strings.Join(words, "\n")), "restore")
	if out := w.ok(call{}); !strings.Contains(out, "remember me") {
		t.Errorf("after the second restore: %q", out)
	}

	// On a computer with no history yet, restore puts the key in place.
	fresh := newWorld(t)
	out = fresh.ok(pipe(strings.Join(words, " ")), "restore")
	if !strings.Contains(out, "no history") {
		t.Errorf("restore without a history: %q", out)
	}
	if out := fresh.ok(call{}, "recovery"); strings.Join(strings.Fields(out), " ") != strings.Join(words, " ") {
		t.Errorf("the new history has other words: %q", out)
	}
}

func TestHelpAndVersion(t *testing.T) {
	w := newWorld(t)
	out := w.ok(call{}, "--help")
	for _, word := range []string{"nclip recovery", "nclip restore", `\#invoice`, "@!now-7d", "--reveal", "NCLIP_AS",
		"nclip --trash", "/trash", "/p pictures", "//p", "nclip -gc", "-gc 7", "nclip config", "recovery > ", "recovery -o", "restore < ", "restore -i", "********", "/?"} {
		if !strings.Contains(out, word) {
			t.Errorf("--help doesn't mention %s", word)
		}
	}
	// -h and /? are the same help.
	if w.ok(call{}, "-h") != out || w.ok(call{}, "/?") != out {
		t.Error("-h or /? print something else than --help")
	}
	if out := w.ok(call{}, "--version"); !strings.HasPrefix(out, "nclip ") {
		t.Errorf("--version: %q", out)
	}
	// Neither creates a history.
	if _, err := os.Stat(w.home); err == nil {
		t.Error("--help created the history folder")
	}
}

// nclip never brings the recovery words up by itself.
func TestNoNagging(t *testing.T) {
	w := newWorld(t)
	code, out, errOut := w.run(pipe("first copy ever"))
	if code != 0 || strings.Contains(strings.ToLower(out+errOut), "recover") || strings.Count(out, "\n") != 1 {
		t.Errorf("first run: %q %q", out, errOut)
	}
	code, out, errOut = w.run(call{})
	if code != 0 || errOut != "" || strings.Contains(strings.ToLower(out), "recover") {
		t.Errorf("list: %q %q", out, errOut)
	}
}

// slow is a pipe whose command takes its time before it says anything.
type slow struct {
	wait time.Duration
	rest *strings.Reader
}

func (s *slow) Read(p []byte) (int, error) {
	time.Sleep(s.wait)
	s.wait = 0
	return s.rest.Read(p)
}

// A silent pipe is waited for, and nclip says so; what comes late is stored.
func TestSilentPipe(t *testing.T) {
	w := newWorld(t)
	patience = 20 * time.Millisecond
	defer func() { patience = 2 * time.Second }()
	var stdout, stderr bytes.Buffer
	env := Env{Args: []string{"#late"}, Stdin: &slow{200 * time.Millisecond, strings.NewReader("came late\n")}, StdinPiped: true,
		Stdout: &stdout, Stderr: &stderr, Home: w.home, Getenv: func(string) string { return "" }, Now: func() time.Time { return w.now },
		SetClipboard: func(text string, _ bool) error { w.clip = text; return nil }, Decode: func(b []byte) string { return string(b) },
		ForegroundTitle: func() string { return "" }}
	if code := Run(env); code != 0 || !strings.Contains(stderr.String(), "waiting for input to store") || !strings.Contains(stdout.String(), "came late") || w.clip != "came late" {
		t.Errorf("exit %d, %q, %q, clipboard %q", code, stdout.String(), stderr.String(), w.clip)
	}
	// A pipe that answers in time gets no such line.
	stderr.Reset()
	env.Stdin = strings.NewReader("in time")
	if code := Run(env); code != 0 || stderr.Len() != 0 {
		t.Errorf("exit %d, %q", code, stderr.String())
	}
}

func TestGetText(t *testing.T) {
	w := newWorld(t)
	setText := func(id int64, text string) {
		t.Helper()
		s, err := app.OpenStore(w.home)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, err := s.SetText(id, text); err != nil {
			t.Fatal(err)
		}
	}
	shot := func(content, title string) store.Entry {
		return w.copy(store.New{Kind: store.Picture, PNG: []byte(content), Width: 9, Height: 9, Title: title})
	}
	read := shot("says: never asked", "Invoice") // 1: the watcher has read it
	setText(read.ID, "Rechnung für Jörg\nBetrag: 148,00 €")
	blank := shot("says: ", "Photo") // 2: read, and nothing in it
	setText(blank.ID, "")
	w.copy(store.New{Content: "a note", App: "word"})  // 3
	shot("says: Größe 12", "Fresh")                    // 4: not looked at yet
	shot("says: password: "+"Sommer2026!x", "Login")   // 5: not looked at yet, and a secret
	w.copy(store.New{Content: "the newest is a text"}) // 6

	// What the watcher has read is printed as it is; a terminal gets its line end.
	if out := w.ok(call{}, "get", "--text", "1"); out != "Rechnung für Jörg\nBetrag: 148,00 €" || w.reads != 0 {
		t.Errorf("get --text 1: %q, %d read", out, w.reads)
	}
	if out := w.ok(call{terminal: true}, "get", "--text", "1"); out != "Rechnung für Jörg\nBetrag: 148,00 €\n" {
		t.Errorf("get --text 1 on a terminal: %q", out)
	}
	file := filepath.Join(t.TempDir(), "text.txt")
	w.ok(call{}, "get", "--text", "1", "-o", file)
	if got, _ := os.ReadFile(file); string(got) != "Rechnung für Jörg\nBetrag: 148,00 €" {
		t.Errorf("get --text -o: %q", got)
	}
	// A picture without text gives nothing, and that is no error.
	if out := w.ok(call{}, "get", "--text", "2"); out != "" || w.reads != 0 {
		t.Errorf("a picture without text: %q", out)
	}
	// A word that is written in a picture finds it.
	if out := w.ok(call{as: "kowalski"}, "-v", "rechnung"); !strings.HasPrefix(out, "00001  picture  ") {
		t.Errorf("search by a picture's text: %q", out)
	}
	// Of an entry that is no picture, --text changes nothing.
	if out := w.ok(call{}, "get", "--text", "3"); out != "a note" {
		t.Errorf("get --text on a text: %q", out)
	}

	// A picture not looked at yet is read now, once, and its text kept.
	if out := w.ok(call{as: "kowalski"}, "get", "--text", "4"); out != "Größe 12" || w.reads != 1 {
		t.Errorf("an unread picture: %q, %d read", out, w.reads)
	}
	if out := w.ok(call{}, "get", "--text", "4"); out != "Größe 12" || w.reads != 1 {
		t.Errorf("the same again: %q, %d read", out, w.reads)
	}
	// "last" is the newest picture. For an AI that is not 5: it is read
	// first, its text is a secret, and so the picture is not there for the
	// AI, which gets the newest one before it.
	if out := w.ok(call{as: "kowalski"}, "get", "--text", "last"); out != "Größe 12" || w.reads != 2 {
		t.Errorf("an AI's newest picture, behind a secret one: %q, %d read", out, w.reads)
	}
	for _, args := range [][]string{{"get", "--text", "5"}, {"get", "5"}, {"login"}, {"#type:picture", "0x5"}} {
		if code, out, _ := w.run(call{as: "kowalski"}, args...); code != 1 || out != "" {
			t.Errorf("an AI running %v on the secret picture: exit %d, %q", args, code, out)
		}
	}
	// A person gets it masked, and whole with --reveal.
	if out := w.ok(call{}, "get", "--text", "last"); out != "pas********!x" {
		t.Errorf("a person's get --text on a secret picture: %q", out)
	}
	if out := w.ok(call{}, "get", "--text", "--reveal", "5"); out != "password: "+"Sommer2026!x" {
		t.Errorf("with --reveal: %q", out)
	}

	// A picture that can't be read says so and stays unread.
	shot("unreadable", "Broken") // 7
	if code, out, errOut := w.run(call{}, "get", "--text", "7"); code != 1 || out != "" || !strings.Contains(errOut, "entry 00007 was not read") {
		t.Errorf("an unreadable picture: exit %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := w.run(call{}, "get", "--text", "--image", "1"); code != 2 || !strings.Contains(errOut, "not both") {
		t.Errorf("--text with --image: exit %d, %q", code, errOut)
	}
}

// What is written in a picture can make it a secret, and nobody knows
// before it was read. Until then an AI gets nothing of it.
func TestPicturesNotReadYetAndAIs(t *testing.T) {
	w := newWorld(t)
	shot := func(content, title string) store.Entry {
		return w.copy(store.New{Kind: store.Picture, PNG: []byte(content), Width: 9, Height: 9, Title: title})
	}
	unread := func(id int64) bool {
		t.Helper()
		s, err := app.OpenStore(w.home)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		e, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		return !e.Read
	}
	ai := call{as: "kowalski"}
	w.copy(store.New{Content: "a note", App: "word"}) // 1
	shot("says: Umsatz 2026", "Chart")                // 2
	w.ok(call{}, "get", "--text", "2")                // the watcher has read it
	shot("says: Größe 12", "Sizes")                   // 3: not looked at yet
	shot("says: password: "+"Sommer2026!x", "Login")  // 4: not looked at yet, and a secret
	shot("unreadable", "Broken")                      // 5: Windows fails on it
	w.reads = 0

	// A person's list has all of them.
	if out := w.ok(call{}); strings.Count(out, "\n") != 5 {
		t.Errorf("a person's list: %q", out)
	}
	// An AI's list and searches have the picture that was read, and none of
	// the three that were not: not by their window, not by their type, not
	// by their number. Nothing is read for a list.
	if out := w.ok(ai, "-v"); strings.Count(out, "\n") != 2 || !strings.Contains(out, "00002  picture") || !strings.Contains(out, "a note") {
		t.Errorf("an AI's list: %q", out)
	}
	if out := w.ok(ai, "-v", "#type:picture"); strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "00002  ") {
		t.Errorf("an AI's pictures: %q", out)
	}
	for _, query := range []string{"sizes", "login", "broken", "0x3 0x4 0x5", "0x4 @!today", "sommer2026", "password"} {
		if code, out, _ := w.run(ai, query); code != 1 || out != "" {
			t.Errorf("an AI searching %s: exit %d, %q", query, code, out)
		}
	}
	if w.reads != 0 {
		t.Errorf("%d pictures were read for lists", w.reads)
	}

	// Asked for by its number, a picture is read first. The one with the
	// password is a secret from then on, and the AI gets none of it: not the
	// picture, not its text, not into a file, and it can't tag or delete it.
	file := filepath.Join(t.TempDir(), "x.png")
	for _, args := range [][]string{{"get", "4"}, {"get", "--image", "4"}, {"get", "4", "-o", file}, {"get", "--reveal", "4"},
		{"0x4"}, {"-b", "0x4"}, {"0x4", "-o", file},
		{"get", "--text", "4"}, {"tag", "4", "#mine"}, {"untag", "4", "#secret"}, {"delete", "4"}} {
		code, out, errOut := w.run(ai, args...)
		if _, err := os.Stat(file); code != 1 || out != "" || !strings.Contains(errOut, "entry 00004 is secret") || strings.Contains(errOut, "Sommer") || err == nil {
			t.Errorf("an AI running %v on a picture with a password: exit %d, %q, %q, file %v", args, code, out, errOut, err)
		}
	}
	if w.reads != 1 || unread(4) {
		t.Errorf("the picture with the password was read %d times, still unread: %v", w.reads, unread(4))
	}

	// One that Windows can't read is not given either, and stays unread, to
	// be tried again. Nothing of what failed says what is in it.
	for _, args := range [][]string{{"get", "5"}, {"get", "--image", "5"}, {"get", "5", "-o", file}, {"get", "--text", "5"},
		{"0x5"}, {"-b", "0x5"}, {"-l"}, {"-l", "-b"}, {"-l", "--image"}, {"-l", "broken"}, {"-l", "2"}, {"-l", "-o", file},
		{"tag", "5", "#mine"}, {"delete", "5"}, {"get", "last"}, {"get", "--image", "last"}, {"get", "--text", "last"}} {
		code, out, errOut := w.run(ai, args...)
		if _, err := os.Stat(file); code != 1 || out != "" || !strings.Contains(errOut, "entry 00005 is a picture that could not be read") || err == nil {
			t.Errorf("an AI running %v on a picture that can't be read: exit %d, %q, %q, file %v", args, code, out, errOut, err)
		}
	}
	if !unread(5) {
		t.Error("a picture that could not be read counts as looked at")
	}
	// A person gets it as before.
	if out := w.ok(call{}, "get", "5"); out != "unreadable" {
		t.Errorf("a person's get of it: %q", out)
	}
	if out := w.ok(call{}); strings.Count(out, "\n") != 5 {
		t.Errorf("an AI's tag or delete went through: %q", out)
	}

	// Once the one that can't be read is gone, "last" is the newest picture
	// an AI may have: 4 is a secret, so 3, which is read first and is none.
	w.ok(call{}, "delete", "5")
	w.reads = 0
	if out := w.ok(ai, "get", "--image", "last"); out != "says: Größe 12" || w.reads != 1 || unread(3) {
		t.Errorf("an AI's newest picture: %q, %d read", out, w.reads)
	}
	// Read and no secret, it is in the AI's list and found by what it says.
	if out := w.ok(ai, "-v", "#type:picture"); strings.Count(out, "\n") != 2 || !strings.HasPrefix(out, "00003  ") {
		t.Errorf("an AI's pictures afterwards: %q", out)
	}
	if out := w.ok(ai, "-v", "größe"); !strings.HasPrefix(out, "00003  picture") {
		t.Errorf("an AI searching a word of it: %q", out)
	}
	if out := w.ok(ai, "get", "3"); out != "says: Größe 12" || w.reads != 1 {
		t.Errorf("an AI's get of it: %q, %d read", out, w.reads)
	}

	// On a computer where Windows has no text recognition at all, no picture
	// can be read, and nobody knows what is written in one. There a picture
	// stays unread: an AI gets it by no way, and is told why. A person gets
	// the picture, and for its text is told why there is none.
	shot("says: nobody reads this", "Photo") // 6
	none := call{as: "kowalski", noReader: true}
	for _, args := range [][]string{{"get", "6"}, {"0x6"}, {"-b", "0x6"}, {"get", "--text", "6"}, {"-l"}, {"-l", "--image"}, {"get", "last"}, {"tag", "6", "#mine"}} {
		code, out, errOut := w.run(none, args...)
		if code != 1 || out != "" || !strings.Contains(errOut, "entry 00006 is a picture that could not be read") || !strings.Contains(errOut, app.ErrNoReader.Error()) {
			t.Errorf("an AI running %v without any recognition: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if out := w.ok(none, "-v", "#type:picture"); strings.Contains(out, "00006") || !unread(6) {
		t.Errorf("an AI's list without any recognition: %q, unread %v", out, unread(6))
	}
	person := call{noReader: true}
	code, out, errOut := w.run(person, "get", "--text", "6")
	if code != 1 || out != "" || !strings.Contains(errOut, "entry 00006 was not read") || !strings.Contains(errOut, app.ErrNoReader.Error()) || !unread(6) {
		t.Errorf("a person's get --text without any recognition: exit %d, %q, %q, unread %v", code, out, errOut, unread(6))
	}
	if out := w.ok(person, "get", "6"); out != "says: nobody reads this" || !unread(6) {
		t.Errorf("a person's get of the picture without any recognition: %q, unread %v", out, unread(6))
	}
	// Once Windows has a language, it is read when an AI asks for it.
	if out := w.ok(ai, "0x6"); out != "says: nobody reads this" || unread(6) {
		t.Errorf("an AI's get once there is a language: %q, unread %v", out, unread(6))
	}
}

// One entry printed whole: the newest with -l, one from the top with -l and
// a count, the newest a search finds with -l and the search, and the one
// whose number is all that was asked for.
func TestOneEntryWhole(t *testing.T) {
	w := newWorld(t)
	w.copy(store.New{Content: "the oldest\nof two lines\n"})                                                      // 1
	w.copy(store.New{Content: "invoice 4711 for Jörg", Tags: []string{"invoice"}})                                // 2
	w.copy(store.New{Kind: store.Picture, PNG: []byte("says: Umsatz 2026"), Width: 8, Height: 6, Title: "Chart"}) // 3
	w.copy(store.New{Kind: store.Picture, PNG: []byte("says: "), Width: 4, Height: 2, Title: "Photo"})            // 4: nothing is written in it
	w.copy(store.New{Content: "invoice 4712"})                                                                    // 5
	w.copy(store.New{Content: "2 + 2"})                                                                           // 6
	w.ok(call{}, "get", "--text", "3")                                                                            // the watcher has read the pictures
	w.ok(call{}, "get", "--text", "4")
	w.reads = 0
	term := call{terminal: true, width: 80}

	for args, want := range map[string]string{
		"-l":           "2 + 2",
		"-l 1":         "2 + 2",
		"-l 2":         "invoice 4712",
		"-l 6":         "the oldest\nof two lines\n",
		"2 -l":         "invoice 4712",
		"-l invoice":   "invoice 4712",
		"-l 2 invoice": "invoice 4711 for Jörg",
		"-l #invoice":  "invoice 4711 for Jörg",
		"-l -- 2":      "2 + 2", // after --, a number is a word to search for
		"-l -- 4711":   "invoice 4711 for Jörg",
		"0x2":          "invoice 4711 for Jörg",
		`\0x00002`:     "invoice 4711 for Jörg",
		"get 2":        "invoice 4711 for Jörg",
		"-b 0x1":       "the oldest\nof two lines\n",
		"-l -b":        "2 + 2",
		"-l 3":         "says: ", // a picture into a pipe is its file
		"0x3":          "says: Umsatz 2026",
		"-b 0x3":       "says: Umsatz 2026",
		"-l --image":   "says: ",
		"-l 2 --image": "says: Umsatz 2026",
		"-l --text":    "",
		"-l 2 --text":  "Umsatz 2026",
		"--text 0x3":   "Umsatz 2026",
		"-l chart":     "says: Umsatz 2026",
		"-l -n 5 -v":   "2 + 2",
	} {
		if out := w.ok(call{}, strings.Fields(args)...); out != want {
			t.Errorf("nclip %s: %q, want %q", args, out, want)
		}
	}
	// On a terminal a text ends its line, and a picture is what is written
	// in it; one without any text is its line of the list.
	for args, want := range map[string]string{
		"-l":       "2 + 2\n",
		"0x1":      "the oldest\nof two lines\n",
		"0x3":      "Umsatz 2026\n",
		"-l 4":     "Umsatz 2026\n",
		"get 3":    "Umsatz 2026\n",
		"0x4":      "Photo · 4×2\n",
		"-l 3":     "Photo · 4×2\n",
		"-v 0x4":   "00004  picture  2026-12-02 18:24  Photo · 4×2\n",
		"-l photo": "Photo · 4×2\n",
	} {
		if out := w.ok(term, strings.Fields(args)...); out != want {
			t.Errorf("nclip %s at a terminal: %q, want %q", args, out, want)
		}
	}
	// With anything beside it a number is a search, and lists.
	if out := w.ok(call{}, "-v", "0x2", "0x5"); strings.Count(out, "\n") != 2 || !strings.HasPrefix(out, "00005  text  ") {
		t.Errorf("two numbers: %q", out)
	}
	if out := w.ok(call{}, "0x2", "invoice"); out != "invoice 4711 for Jörg\n" {
		t.Errorf("a number and a word: %q", out)
	}
	// "last" is a word like any other.
	w.copy(store.New{Content: "the last straw"}) // 7
	if out := w.ok(call{}, "last"); out != "the last straw\n" {
		t.Errorf("nclip last: %q", out)
	}
	if code, _, errOut := w.run(call{}, "-l", "nowhere"); code != 1 || !strings.Contains(errOut, "nothing found") {
		t.Errorf("-l with a search that finds nothing: exit %d, %q", code, errOut)
	}
	if code, _, errOut := w.run(call{}, "-l", "99"); code != 1 || !strings.Contains(errOut, "nothing found") {
		t.Errorf("-l 99: exit %d, %q", code, errOut)
	}
	if code, _, errOut := w.run(call{}, "0x63"); code != 1 || !strings.Contains(errOut, "no entry 00063") {
		t.Errorf("a number that is no entry: exit %d, %q", code, errOut)
	}

	// -b is for a file or a pipe. A terminal gets one line that says so, and
	// nothing of the entry; -o takes it from a terminal too.
	for _, args := range [][]string{{"-b", "0x3"}, {"-l", "-b"}, {"-b", "0x1"}, {"get", "-b", "1"}} {
		code, out, errOut := w.run(term, args...)
		if code != 1 || out != "" || strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, "> file") || strings.Contains(errOut, "oldest") {
			t.Errorf("nclip %v at a terminal: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	file := filepath.Join(t.TempDir(), "out.bin")
	for args, want := range map[string]string{"-b 0x3": "says: Umsatz 2026", "-b 0x1": "the oldest\nof two lines\n", "0x3": "says: Umsatz 2026", "-l": "the last straw"} {
		if out := w.ok(term, append(strings.Fields(args), "-o", file)...); out != "" {
			t.Errorf("nclip %s -o printed %q", args, out)
		}
		if raw, _ := os.ReadFile(file); string(raw) != want {
			t.Errorf("nclip %s -o wrote %q, want %q", args, raw, want)
		}
	}
	for args, want := range map[string]string{"-b": "-b gives one entry", "-b invoice": "-b gives one entry", "-b --text 0x3": "leave out --text", "-l --text --image": "not both"} {
		if code, out, errOut := w.run(call{}, strings.Fields(args)...); code != 2 || out != "" || !strings.Contains(errOut, want) {
			t.Errorf("nclip %s: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if w.reads != 0 {
		t.Errorf("%d pictures were read; the watcher had read them all", w.reads)
	}
}
