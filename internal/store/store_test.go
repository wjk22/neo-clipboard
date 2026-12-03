package store

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/query"
)

func testKey() []byte {
	key := make([]byte, 32)
	rand.Read(key)
	return key
}

func open(t *testing.T) (*Store, string, []byte) {
	t.Helper()
	// A folder name with a space, an umlaut and a percent sign: the database
	// path goes through a URI.
	dir := filepath.Join(t.TempDir(), "Jörg 100% nclip")
	key := testKey()
	s, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, dir, key
}

func q(t *testing.T, s string) query.Query {
	t.Helper()
	parsed, err := query.Parse([]string{s}, time.Date(2026, 12, 2, 18, 21, 30, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func numbers(es []Entry) []int64 {
	out := []int64{}
	for _, e := range es {
		out = append(out, e.ID)
	}
	return out
}

func find(t *testing.T, s *Store, f Filter) []int64 {
	t.Helper()
	es, err := s.Find(f)
	if err != nil {
		t.Fatal(err)
	}
	return numbers(es)
}

var day = time.Date(2026, 12, 2, 18, 0, 0, 0, time.Local)

func add(t *testing.T, s *Store, n New) Entry {
	t.Helper()
	if n.At.IsZero() {
		n.At = day
	}
	if n.Copier == "" {
		n.Copier = "wojtek"
	}
	if n.Kind == "" {
		n.Kind = Classify(n.Content, n.Secret)
	}
	e, err := s.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestClassify(t *testing.T) {
	for text, want := range map[string]string{
		"hello":                                         Text,
		"see https://example.com for more":              Text,
		" https://example.com/a?b=c#d \r\n":             Link,
		"ftp://files.example.com/x":                     Link,
		"ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a": Secret,
		"https://user:hunter2secret@example.com/":       Secret, // a URL with a password is a secret first
	} {
		if got := Classify(text, false); got != want {
			t.Errorf("Classify(%q) = %s, want %s", text, got, want)
		}
	}
	if got := Classify("1234", true); got != Secret {
		t.Errorf("a marked copy is %s", got)
	}
}

func TestEveryCopyIsItsOwnEntry(t *testing.T) {
	s, _, _ := open(t)
	a := add(t, s, New{Content: "Neuer Zollhof 3", App: "firefox", Title: "Contact – Mozilla Firefox"})
	b := add(t, s, New{Content: "Neuer Zollhof 3", App: "thunderbird", Title: "Re: Address", At: day.Add(time.Hour)})
	if a.ID != 1 || b.ID != 2 || Number(b.ID) != "00002" {
		t.Fatalf("numbers %d, %d", a.ID, b.ID)
	}
	if got := find(t, s, Filter{Query: q(t, "zollhof")}); !reflect.DeepEqual(got, []int64{2, 1}) {
		t.Errorf("both copies, newest first: %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "#app:thunderbird")}); !reflect.DeepEqual(got, []int64{2}) {
		t.Errorf("by app: %v", got)
	}
	e, err := s.Get(1)
	if err != nil || e.App != "firefox" || e.Title != "Contact – Mozilla Firefox" || !e.At.Equal(day) ||
		e.Copier != "wojtek" || e.Kind != Text || e.Lines != 1 || !reflect.DeepEqual(e.Tags, []string{"app:firefox", "type:text"}) {
		t.Errorf("entry 1: %+v, %v", e, err)
	}
}

func TestNumbersAreNeverReused(t *testing.T) {
	s, dir, key := open(t)
	add(t, s, New{Content: "one"})
	two := add(t, s, New{Content: "two"})
	if err := s.Delete(two.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(two.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted entry: %v", err)
	}
	if err := s.Delete(two.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting twice: %v", err)
	}
	if got := find(t, s, Filter{Query: q(t, "two")}); len(got) != 0 {
		t.Errorf("deleted entry is still found: %v", got)
	}
	// Also after the program starts again.
	s.Close()
	s2, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if three := add(t, s2, New{Content: "three"}); three.ID != 3 {
		t.Errorf("the entry after a deleted 2 is %d, want 3", three.ID)
	}
}

func TestSearch(t *testing.T) {
	s, _, _ := open(t)
	add(t, s, New{Content: "Rechnung Müller GmbH\nBetrag 120 EUR\nfällig 2026-12-15", App: "acrobat", Title: "Rechnung-4711.pdf", At: day.AddDate(0, 0, -1)}) // 1, yesterday
	add(t, s, New{Content: "https://github.com/wjk22/neo-clipboard", App: "firefox", Title: "neo-clipboard"})                                                 // 2
	add(t, s, New{Content: "error: connection refused", Copier: "kowalski", App: "nclip", Tags: []string{"error", "buildlog"}})                               // 3
	add(t, s, New{Content: "meeting notes", Copier: "wojtek-work", App: "code", Title: "notes.md - Visual Studio Code"})                                      // 4
	add(t, s, New{Kind: File, Content: "C:\\Users\\wjk\\Downloads\\offer.pdf\nC:\\Users\\wjk\\Downloads\\Müller Angebot.docx", App: "explorer"})              // 5
	add(t, s, New{Content: "wojtekish", Copier: "wojtekx"})                                                                                                   // 6

	for query, want := range map[string][]int64{
		"":                                      {6, 5, 4, 3, 2, 1},
		"muller":                                {5, 1}, // folded, in content and in a path
		"MÜLL":                                  {5, 1}, // a prefix
		"rechn betrag":                          {1},
		"betrag zzz":                            {},
		"4711":                                  {1}, // the window title
		"visual studio":                         {4},
		"firefox":                               {2}, // a tag's word
		"buildlog":                              {3},
		"github.com/wjk22":                      {2},
		"clipboard":                             {2}, // a word inside the URL
		"board":                                 {},  // words are matched from their start
		"#error":                                {3},
		"#Error #buildlog":                      {3},
		"#error #nothing":                       {},
		"#type:link":                            {2},
		"#type:file":                            {5},
		"#app:firefox":                          {2},
		"@kowalski":                             {3},
		"@wojtek":                               {5, 4, 2, 1}, // wojtek and wojtek-work, not wojtekx
		"@wojtek-work":                          {4},
		"@WOJTEKX":                              {6},
		"@nobody":                               {},
		"0x3":                                   {3},
		"0x00003 0x5":                           {5, 3},
		"0x3 #error":                            {3},
		"0x3 #type:link":                        {},
		"0x63":                                  {},
		"@!yesterday":                           {1},
		"@!today":                               {6, 5, 4, 3, 2},
		"@!now-1d":                              {6, 5, 4, 3, 2, 1},
		"@!now-10m":                             {},
		"@!now-30m":                             {6, 5, 4, 3, 2},
		"@!2026-12-01":                          {1},
		"@!2026-12":                             {6, 5, 4, 3, 2, 1},
		"@!2025":                                {},
		"muller @!today":                        {5},
		"@kowalski @!today":                     {3},
		"error @kowalski #buildlog @!today 0x3": {3},
		`"quoted" 'words'`:                      {},
	} {
		got := find(t, s, Filter{Query: q(t, query), Limit: 100})
		if !reflect.DeepEqual(got, append([]int64{}, want...)) {
			t.Errorf("%q found %v, want %v", query, got, want)
		}
	}
	if got := find(t, s, Filter{Limit: 2}); !reflect.DeepEqual(got, []int64{6, 5}) {
		t.Errorf("limit 2: %v", got)
	}
	// Reading on from where a list ended, and one copier's entries exactly.
	if got := find(t, s, Filter{Limit: 2, Before: 5}); !reflect.DeepEqual(got, []int64{4, 3}) {
		t.Errorf("limit 2 before 5: %v", got)
	}
	if got := find(t, s, Filter{Copier: "wojtek-work"}); !reflect.DeepEqual(got, []int64{4}) {
		t.Errorf("copier wojtek-work: %v", got)
	}
	if got := find(t, s, Filter{Copier: "wojtek"}); len(got) != 0 && got[0] == 4 {
		t.Errorf("the exact copier wojtek found a persona's entry: %v", got)
	}
	if _, err := s.Tag(1, []string{"buildlog", "invoice"}); err != nil {
		t.Fatal(err)
	}
	if tags, err := s.Tags(); err != nil || !reflect.DeepEqual(tags, []string{"buildlog", "error", "invoice"}) {
		t.Errorf("known tags: %v, %v", tags, err)
	}
	if got := find(t, s, Filter{Kind: File}); !reflect.DeepEqual(got, []int64{5}) {
		t.Errorf("kind file: %v", got)
	}
	e, _ := s.Get(1)
	if e.Lines != 3 {
		t.Errorf("three lines counted as %d", e.Lines)
	}
	if e, _ := s.Get(5); e.Lines != 2 {
		t.Errorf("two files counted as %d", e.Lines)
	}
}

func TestLineCount(t *testing.T) {
	s, _, _ := open(t)
	for text, want := range map[string]int{"a": 1, "a\n": 1, "a\nb": 2, "a\r\nb\r\n": 2, "a\n\nb": 3, "a\n\n": 2} {
		if e := add(t, s, New{Content: text}); e.Lines != want {
			t.Errorf("%q has %d lines, want %d", text, e.Lines, want)
		}
	}
}

func TestTagsFollowTheContent(t *testing.T) {
	s, _, _ := open(t)
	first := add(t, s, New{Content: "DE89 3704 0044 0532 0130 00", App: "firefox"})
	if _, err := s.Tag(first.ID, []string{"#MyIBAN", "bank"}); err != nil {
		t.Fatal(err)
	}
	if e, _ := s.Tag(first.ID, []string{"myiban"}); !reflect.DeepEqual(e.Tags, []string{"app:firefox", "bank", "myiban", "type:text"}) {
		t.Errorf("tagging twice: %v", e.Tags)
	}
	again := add(t, s, New{Content: "DE89 3704 0044 0532 0130 00", App: "excel"})
	if !reflect.DeepEqual(again.Tags, []string{"app:excel", "bank", "myiban", "type:text"}) {
		t.Errorf("a new copy of tagged content has %v", again.Tags)
	}
	other := add(t, s, New{Content: "DE89 3704 0044 0532 0130 01"})
	if !reflect.DeepEqual(other.Tags, []string{"type:text"}) {
		t.Errorf("other content has %v", other.Tags)
	}
	if got := find(t, s, Filter{Query: q(t, "#myiban")}); !reflect.DeepEqual(got, []int64{2, 1}) {
		t.Errorf("#myiban finds %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "bank")}); !reflect.DeepEqual(got, []int64{2, 1}) {
		t.Errorf("the word bank finds %v", got)
	}
	for _, bad := range []string{"", "#", "two words", "app:firefox", "#type:secret", "TYPE:x"} {
		if _, err := s.Tag(first.ID, []string{bad}); err == nil {
			t.Errorf("tag %q was accepted", bad)
		}
	}
	if _, err := s.Tag(99, []string{"x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("tagging a missing entry: %v", err)
	}
}

func TestSecrets(t *testing.T) {
	s, _, _ := open(t)
	token := add(t, s, New{Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a", App: "firefox", Title: "Personal access tokens"}) // 1
	marked := add(t, s, New{Content: "hunter2", Secret: true, App: "bitwarden", Title: "Bitwarden"})                                   // 2
	plain := add(t, s, New{Content: "the bank statement for hunter", App: "firefox"})                                                  // 3
	if token.Kind != Secret || !token.Secret() || marked.Kind != Secret || !marked.Secret() || plain.Secret() {
		t.Fatalf("kinds: %s %s %s", token.Kind, marked.Kind, plain.Kind)
	}
	// A secret is not found by its content, only by tags, app and title.
	for query, want := range map[string][]int64{
		"ghp":           {},
		"hunter2":       {},
		"hunter":        {3},
		"#secret":       {2, 1},
		"#type:secret":  {2, 1},
		"bitwarden":     {2},
		"access tokens": {1},
	} {
		if got := find(t, s, Filter{Query: q(t, query)}); !reflect.DeepEqual(got, append([]int64{}, want...)) {
			t.Errorf("%q found %v, want %v", query, got, want)
		}
	}
	// For an AI, secrets are not there.
	for query, want := range map[string][]int64{"": {3}, "#secret": {}, "bitwarden": {}, "0x1": {}, "firefox": {3}} {
		if got := find(t, s, Filter{Query: q(t, query), HideSecret: true}); !reflect.DeepEqual(got, append([]int64{}, want...)) {
			t.Errorf("for an AI, %q found %v, want %v", query, got, want)
		}
	}
	// Tagging by hand hides it, takes its content out of the index, and a
	// later copy of the same content is secret too.
	if _, err := s.Tag(plain.ID, []string{"secret"}); err != nil {
		t.Fatal(err)
	}
	if got := find(t, s, Filter{Query: q(t, "hunter")}); len(got) != 0 {
		t.Errorf("content of a hand-tagged secret is still found: %v", got)
	}
	if got := find(t, s, Filter{HideSecret: true}); len(got) != 0 {
		t.Errorf("an AI still sees %v", got)
	}
	again := add(t, s, New{Content: "the bank statement for hunter"})
	if !again.Secret() || again.Kind != Text {
		t.Errorf("a new copy of secret content: kind %s, tags %v", again.Kind, again.Tags)
	}
	if got := find(t, s, Filter{Query: q(t, "statement")}); len(got) != 0 {
		t.Errorf("the new copy's content is found: %v", got)
	}
}

func TestPictures(t *testing.T) {
	s, dir, _ := open(t)
	png := []byte("\x89PNG\r\n\x1a\nnot really a picture")
	at := time.Date(2026, 12, 2, 18, 19, 3, 0, time.Local)
	e := add(t, s, New{Kind: Picture, PNG: png, Width: 1280, Height: 400, At: at, App: "firefox", Title: "Tasks – Roundtable"})
	if e.File != "images/2026/12/2026-12-02 18-19-03 00001.png" {
		t.Fatalf("file %q", e.File)
	}
	got, err := os.ReadFile(s.Path(e))
	if err != nil || !bytes.Equal(got, png) {
		t.Fatalf("the picture file: %v", err)
	}
	if s.Path(e) != filepath.Join(dir, "images", "2026", "12", "2026-12-02 18-19-03 00001.png") {
		t.Errorf("path %q", s.Path(e))
	}
	back, _ := s.Get(e.ID)
	if back.Width != 1280 || back.Height != 400 || back.Kind != Picture || back.File != e.File {
		t.Errorf("stored as %+v", back)
	}
	if got := find(t, s, Filter{Query: q(t, "roundtable #type:picture")}); !reflect.DeepEqual(got, []int64{1}) {
		t.Errorf("found by its window title: %v", got)
	}
	// The same picture again: its own file, and the first one's tags.
	s.Tag(e.ID, []string{"bug"})
	second := add(t, s, New{Kind: Picture, PNG: png, At: at.Add(time.Minute)})
	if second.File == e.File || !reflect.DeepEqual(second.Tags, []string{"bug", "type:picture"}) {
		t.Errorf("second copy: %q %v", second.File, second.Tags)
	}

	// A picture from the time of one folder per day stays where it is: an
	// entry knows its file.
	old := add(t, s, New{Kind: Picture, PNG: png, At: at.AddDate(0, -1, 0)})
	daily := "images/2026/11/02/" + path.Base(old.File)
	if err := os.MkdirAll(filepath.Join(dir, "images", "2026", "11", "02"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(s.Path(old), filepath.Join(dir, filepath.FromSlash(daily))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE entries SET file = ? WHERE id = ?`, daily, old.ID); err != nil {
		t.Fatal(err)
	}
	if old, _ = s.Get(old.ID); old.File != daily {
		t.Fatalf("the old picture's file is %q", old.File)
	}

	// Files without an entry go at the sweep; other files stay.
	month := filepath.Dir(s.Path(e))
	orphan := filepath.Join(month, "2026-12-02 18-20-00 00063.png")
	moved := filepath.Join(dir, "images", "2026", "10", "2026-12-02 18-19-03 00001.png") // entry 1's name in another folder
	mine := filepath.Join(month, "holiday.png")
	os.MkdirAll(filepath.Dir(moved), 0o700)
	for _, f := range []string{orphan, moved, mine} {
		os.WriteFile(f, png, 0o600)
	}
	n, err := s.Sweep()
	if err != nil || n != 2 {
		t.Fatalf("sweep removed %d, %v", n, err)
	}
	for f, want := range map[string]bool{orphan: false, moved: false, mine: true, s.Path(e): true, s.Path(second): true, filepath.Dir(moved): false, s.Path(old): true} {
		if _, err := os.Stat(f); (err == nil) != want {
			t.Errorf("after the sweep, %s exists: %v, want %v", f, err == nil, want)
		}
	}

	// Deleting an entry deletes its file, and the date folders once empty.
	if err := s.Delete(e.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Path(e)); !os.IsNotExist(err) {
		t.Errorf("the file of a deleted entry is still there")
	}
	if _, err := os.Stat(month); err != nil {
		t.Errorf("the folder went although files are left: %v", err)
	}
	os.Remove(mine)
	if err := s.Delete(second.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(s.Path(old)); err != nil || !bytes.Equal(got, png) {
		t.Errorf("the old picture can't be read: %v", err)
	}
	if err := s.Delete(old.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "images", "2026")); !os.IsNotExist(err) {
		t.Errorf("empty date folders are left")
	}
	if _, err := os.Stat(filepath.Join(dir, "images")); err != nil {
		t.Errorf("the images folder itself went: %v", err)
	}
}

// Nothing a person copied can be read in the files on disk, and only the
// right key opens them.
func TestEncryptedAtRest(t *testing.T) {
	s, dir, key := open(t)
	const needle = "PLAINTEXTNEEDLE"
	for i := 0; i < 50; i++ {
		add(t, s, New{Content: needle + " content " + strings.Repeat("x", i), Title: needle + " title", App: "needleapp", Tags: []string{"needletag"}, Copier: "needlecopier"})
	}
	s.Tag(1, []string{"anotherneedletag"})
	s.Delete(2)
	// While a transaction is open, the journal is on disk too.
	tx, err := s.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`UPDATE entries SET title = title || ' journalled'`); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(dir)
	names := []string{}
	for _, f := range files {
		names = append(names, f.Name())
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{needle, "needle", "SQLite format", "entries", "journalled"} {
			if bytes.Contains(raw, []byte(word)) {
				t.Errorf("%s contains %q in the clear", f.Name(), word)
			}
		}
	}
	if !reflect.DeepEqual(names, []string{"history.db", "history.db-journal"}) {
		t.Errorf("files on disk: %v", names)
	}
	tx.Rollback()
	s.Close()

	wrong := append([]byte{}, key...)
	wrong[0] ^= 1
	if _, err := Open(dir, wrong); !errors.Is(err, ErrWrongKey) {
		t.Errorf("a wrong key: %v", err)
	}
	if _, err := Open(dir, key[:16]); err == nil {
		t.Error("a short key was accepted")
	}
	again, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got := find(t, again, Filter{Query: q(t, needle), Limit: 100}); len(got) != 49 {
		t.Errorf("after reopening, %d of 49 entries are found", len(got))
	}
}

// Two programs share the history: nclipd writes while nclip reads and writes.
func TestTwoPrograms(t *testing.T) {
	a, dir, key := open(t)
	b, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	done := make(chan error, 2)
	for _, s := range []*Store{a, b} {
		go func() {
			for i := 0; i < 100; i++ {
				if _, err := s.Add(New{At: day, Kind: Text, Copier: "w", Content: "shared history"}); err != nil {
					done <- err
					return
				}
				if _, err := s.Find(Filter{Query: query.Query{Words: []string{"shared"}}}); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := find(t, a, Filter{Limit: 1000}); len(got) != 200 {
		t.Errorf("%d of 200 entries arrived", len(got))
	}
	// Every number was given once.
	seen := map[int64]bool{}
	for _, id := range find(t, b, Filter{Limit: 1000}) {
		seen[id] = true
	}
	if len(seen) != 200 {
		t.Errorf("%d distinct numbers for 200 entries", len(seen))
	}
}

// nclip and nclipd tag the same history. What one of them does to an entry
// while the other is about to tag it counts.
func TestTaggingFromTwoPrograms(t *testing.T) {
	a, dir, key := open(t)
	b, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	add := func(content string) Entry {
		t.Helper()
		e, err := a.Add(New{At: day, Kind: Text, Copier: "w", Content: content})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// meanwhile lets one program change an entry in a transaction while the
	// other one's Tag is already under way.
	meanwhile := func(e Entry, change func(tx *sql.Tx) error) error {
		t.Helper()
		tx, err := a.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		tagged := make(chan error, 1)
		go func() {
			_, err := b.Tag(e.ID, []string{"later"})
			tagged <- err
		}()
		time.Sleep(150 * time.Millisecond)
		if err := change(tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return <-tagged
	}
	rows := func(e Entry) (n int) {
		t.Helper()
		if err := a.db.QueryRow(`SELECT (SELECT count(*) FROM tags WHERE entry = ?) + (SELECT count(*) FROM search WHERE rowid = ?)`, e.ID, e.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// One marks the entry secret: its content stays out of the search, and
	// it keeps both tags.
	e := add("the quarterly figures")
	err = meanwhile(e, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO tags(tag, entry) VALUES(?,?)`, SecretTag, e.ID); err != nil {
			return err
		}
		e.Tags = append(e.Tags, SecretTag)
		return index(tx, e)
	})
	if err != nil {
		t.Fatal(err)
	}
	if found := find(t, a, Filter{Query: query.Query{Words: []string{"quarterly"}}}); len(found) != 0 {
		t.Error("a secret's content is in the search after the entry was tagged again")
	}
	if found := find(t, a, Filter{Query: query.Query{Tags: []string{SecretTag, "later"}, Words: []string{"secret", "later"}}}); len(found) != 1 {
		t.Error("the entry lost a tag, or the search does not know it")
	}

	// One deletes the entry: there is nothing to tag, and nothing is left
	// behind.
	e = add("a note to throw away")
	err = meanwhile(e, func(tx *sql.Tx) error {
		for _, q := range []string{`DELETE FROM search WHERE rowid = ?`, `DELETE FROM tags WHERE entry = ?`, `DELETE FROM entries WHERE id = ?`} {
			if _, err := tx.Exec(q, e.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("tagging an entry that was deleted meanwhile: %v", err)
	}
	if n := rows(e); n != 0 {
		t.Errorf("%d rows left of a deleted entry", n)
	}

	// Both tag one entry at the same time: every tag arrives.
	e = add("a line with many tags")
	done := make(chan error, 2)
	for n, s := range []*Store{a, b} {
		go func() {
			for i := 0; i < 30; i++ {
				if _, err := s.Tag(e.ID, []string{fmt.Sprintf("%c%02d", 'a'+n, i)}); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	got, err := a.Get(e.ID)
	if err != nil || len(got.Tags) != 61 { // and #type:text
		t.Fatalf("%d tags of 61 arrived, %v", len(got.Tags), err)
	}
	for _, tag := range got.Tags {
		if strings.HasPrefix(tag, "type:") {
			continue // the other entries have it too
		}
		if found := find(t, b, Filter{Query: query.Query{Words: []string{tag}}}); len(found) != 1 {
			t.Errorf("the search does not know the tag %s", tag)
		}
	}
}

func TestTextInPictures(t *testing.T) {
	s, _, _ := open(t)
	shot := func(name string) Entry {
		return add(t, s, New{Kind: Picture, PNG: []byte("png " + name), Width: 800, Height: 600, Title: name})
	}
	first, second, third := shot("first"), shot("second"), shot("third")
	note := add(t, s, New{Content: "a note"})

	// The newest picture is the next to be looked at; a text entry never is.
	if e, found, err := s.Unread(0); err != nil || !found || e.ID != third.ID || e.Read {
		t.Fatalf("unread: %v %v %v", e.ID, found, err)
	}
	// And the next after one that could not be read is the one before it.
	if e, found, err := s.Unread(third.ID); err != nil || !found || e.ID != second.ID {
		t.Fatalf("unread before the third: %v %v %v", e.ID, found, err)
	}
	if _, found, err := s.Unread(first.ID); err != nil || found {
		t.Fatalf("unread before the first: %v %v", found, err)
	}
	// Nobody knows yet what is written in them: a search that hides what was
	// not looked at has none of the three, by no word and no tag.
	for _, f := range []Filter{{}, {Kind: Picture}, {Query: q(t, "first")}, {Query: q(t, "#type:picture")}} {
		f.HideUnread = true
		if got := find(t, s, f); slices.Contains(got, first.ID) || slices.Contains(got, second.ID) || slices.Contains(got, third.ID) {
			t.Errorf("pictures not looked at yet, for %+v: %v", f.Query, got)
		}
	}
	if got := find(t, s, Filter{HideUnread: true}); !reflect.DeepEqual(got, []int64{note.ID}) {
		t.Errorf("without the pictures not looked at: %v", got)
	}
	if _, err := s.SetText(note.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a text entry took a picture's text: %v", err)
	}

	// Its text is stored, and a word of it finds the picture, umlaut or not.
	e, err := s.SetText(third.ID, "Rechnung für Jörg Müller\nBetrag: 148,00 €")
	if err != nil || !e.Read || e.Secret() || e.Kind != Picture {
		t.Fatalf("set text: %+v %v", e, err)
	}
	for _, word := range []string{"rechnung", "für", "fur", "müller", "betrag"} {
		if got := find(t, s, Filter{Query: q(t, word)}); !reflect.DeepEqual(got, []int64{third.ID}) {
			t.Errorf("%q finds %v", word, got)
		}
	}
	if back, _ := s.Get(third.ID); back.Text != "Rechnung für Jörg Müller\nBetrag: 148,00 €" || !back.Read || back.Content != "" || back.Lines != 0 {
		t.Errorf("read back: %+v", back)
	}
	// Read, it is there for a search that hides what was not looked at.
	if got := find(t, s, Filter{Kind: Picture, HideUnread: true}); !reflect.DeepEqual(got, []int64{third.ID}) {
		t.Errorf("the pictures that were looked at: %v", got)
	}
	// A picture is read once: a second reading, one that found nothing or
	// one that found a password, changes neither its text nor its tags.
	for _, again := range []string{"", "password: " + "Sommer2026!x"} {
		if e, err := s.SetText(third.ID, again); err != nil || e.Text != "Rechnung für Jörg Müller\nBetrag: 148,00 €" || e.Secret() {
			t.Errorf("read a second time as %q: %+v %v", again, e, err)
		}
	}
	if got := find(t, s, Filter{Query: q(t, "rechnung")}); !reflect.DeepEqual(got, []int64{third.ID}) {
		t.Errorf("after a second reading, its word finds %v", got)
	}

	// A picture without text was looked at all the same, and is not asked for again.
	if e, err := s.SetText(second.ID, ""); err != nil || !e.Read || e.Text != "" {
		t.Fatalf("no text: %+v %v", e, err)
	}
	if e, found, _ := s.Unread(0); !found || e.ID != first.ID {
		t.Fatalf("unread after two: %v %v", e.ID, found)
	}

	// A text that looks like a secret makes the picture one: it is tagged,
	// its text is kept but found by no word of it, and an AI's search does
	// not see the picture at all.
	e, err = s.SetText(first.ID, "Login\npassword: "+"Sommer2026!x"+"\nOK")
	if err != nil || !e.Secret() || e.Kind != Picture {
		t.Fatalf("a secret's picture: %+v %v", e, err)
	}
	if back, _ := s.Get(first.ID); !back.Secret() || !strings.Contains(back.Text, "Sommer") {
		t.Errorf("read back: %+v", back)
	}
	for _, word := range []string{"login", "sommer2026", "password"} {
		if got := find(t, s, Filter{Query: q(t, word)}); len(got) != 0 {
			t.Errorf("%q finds the secret picture: %v", word, got)
		}
	}
	if got := find(t, s, Filter{Kind: Picture, HideSecret: true}); !reflect.DeepEqual(got, []int64{third.ID, second.ID}) {
		t.Errorf("pictures for an AI: %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "first")}); !reflect.DeepEqual(got, []int64{first.ID}) {
		t.Errorf("the secret picture by its window: %v", got)
	}
	if _, found, err := s.Unread(0); found || err != nil {
		t.Errorf("unread at the end: %v %v", found, err)
	}

	// A picture someone tags #secret afterwards is no longer found by its text.
	if _, err := s.Tag(third.ID, []string{"secret"}); err != nil {
		t.Fatal(err)
	}
	if got := find(t, s, Filter{Query: q(t, "rechnung")}); len(got) != 0 {
		t.Errorf("a tagged secret is found by its text: %v", got)
	}
	if _, err := s.SetText(99, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such entry: %v", err)
	}
}

func TestHistoriesOfEarlierFormats(t *testing.T) {
	// What nclip wrote before pictures had a text (format 1), before a text
	// had its HTML and RTF beside it (format 2), and before a tag had the
	// time it was given at (format 4).
	for format, undo := range map[int]string{
		1: `ALTER TABLE entries DROP COLUMN text; ALTER TABLE entries DROP COLUMN html; ALTER TABLE entries DROP COLUMN rtf; ALTER TABLE tags DROP COLUMN at; PRAGMA user_version=1`,
		2: `ALTER TABLE entries DROP COLUMN html; ALTER TABLE entries DROP COLUMN rtf; ALTER TABLE tags DROP COLUMN at; PRAGMA user_version=2`,
		4: `UPDATE entries SET text = NULL WHERE kind = 'picture'; ALTER TABLE tags DROP COLUMN at; PRAGMA user_version=4`,
	} {
		s, dir, key := open(t)
		text := add(t, s, New{Content: "from before", Tags: []string{"pin"}})
		shot := add(t, s, New{Kind: Picture, PNG: []byte("png"), Width: 8, Height: 8})
		if _, err := s.db.Exec(undo); err != nil {
			t.Fatal(err)
		}
		s.Close()
		s, err := Open(dir, key)
		if err != nil {
			t.Fatalf("format %d: %v", format, err)
		}
		defer s.Close()
		if got := find(t, s, Filter{}); !reflect.DeepEqual(got, []int64{shot.ID, text.ID}) {
			t.Fatalf("format %d: entries after the change of format: %v", format, got)
		}
		if e, found, err := s.Unread(0); err != nil || !found || e.ID != shot.ID {
			t.Fatalf("format %d: its picture is to be read: %v %v %v", format, e.ID, found, err)
		}
		if _, err := s.SetText(shot.ID, "found again"); err != nil {
			t.Fatal(err)
		}
		if got := find(t, s, Filter{Query: q(t, "again")}); !reflect.DeepEqual(got, []int64{shot.ID}) {
			t.Errorf("format %d: found by its text: %v", format, got)
		}
		// An old text has no other forms, and a new one keeps its own.
		if html, rtf, err := s.Rich(text.ID); err != nil || html != nil || rtf != nil {
			t.Errorf("format %d: forms of an old text: %q %q %v", format, html, rtf, err)
		}
		table := add(t, s, New{Content: "a\tb", HTML: []byte("<table>")})
		if html, _, err := s.Rich(table.ID); err != nil || string(html) != "<table>" {
			t.Errorf("format %d: a new text's HTML: %q %v", format, html, err)
		}
		// A pin of before has no time; one of now comes before it. And the
		// trash is there.
		if _, err := s.Tag(table.ID, []string{"pin"}); err != nil {
			t.Fatal(err)
		}
		if got := find(t, s, Filter{Pins: PinsOnly}); !reflect.DeepEqual(got, []int64{table.ID, text.ID}) {
			t.Errorf("format %d: the pins, an old one and a new one: %v", format, got)
		}
		if err := s.Trash(shot.ID); err != nil {
			t.Errorf("format %d: into the trash: %v", format, err)
		}
		if got := find(t, s, Filter{Trash: true}); !reflect.DeepEqual(got, []int64{shot.ID}) {
			t.Errorf("format %d: the trash: %v", format, got)
		}
	}
}

// An nclip before format 4 noted a picture as looked at, without text, also
// when Windows had no language to read it in. Such a picture was given to
// AIs unseen. The change of format makes every picture without text one
// that was not looked at, once.
func TestPicturesNobodyReadAreReadAgain(t *testing.T) {
	s, dir, key := open(t)
	shot := func(title string, tags ...string) Entry {
		return add(t, s, New{Kind: Picture, PNG: []byte(title), Width: 8, Height: 8, Title: title, Tags: tags})
	}
	login := shot("Login", "work")    // noted as read where nothing could read it
	blank := shot("Blank")            // nothing is written in it
	read := shot("Invoice")           // was read, has a text
	known := shot("Password", "work") // was read, and is a secret by its text
	marked := shot("Marked", SecretTag)
	fresh := shot("Fresh") // was not looked at yet
	text := add(t, s, New{Content: ""})
	for id, was := range map[int64]string{login.ID: "", blank.ID: "", marked.ID: "", read.ID: "Rechnung 4711", known.ID: "password: " + "Sommer" + "2026!x"} {
		if _, err := s.SetText(id, was); err != nil {
			t.Fatal(err)
		}
	}
	forAIs := func() []int64 { return find(t, s, Filter{HideSecret: true, HideUnread: true, Kind: Picture}) }
	if got := forAIs(); !reflect.DeepEqual(got, []int64{read.ID, blank.ID, login.ID}) {
		t.Fatalf("before the change of format an AI's pictures are %v", got)
	}
	reopen := func(as int) {
		t.Helper()
		if as != 0 {
			if _, err := s.db.Exec(`ALTER TABLE tags DROP COLUMN at; PRAGMA user_version=` + strconv.Itoa(as)); err != nil {
				t.Fatal(err)
			}
		}
		s.Close()
		var err error
		if s, err = Open(dir, key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
	}
	reopen(3)

	// The pictures without text are unread again, with the tags they had; a
	// picture with a text keeps it, and nothing else is touched.
	for id, want := range map[int64]struct {
		read bool
		text string
		tags []string
	}{
		login.ID:  {false, "", []string{"type:picture", "work"}},
		blank.ID:  {false, "", []string{"type:picture"}},
		marked.ID: {false, "", []string{"secret", "type:picture"}},
		fresh.ID:  {false, "", []string{"type:picture"}},
		read.ID:   {true, "Rechnung 4711", []string{"type:picture"}},
		known.ID:  {true, "password: " + "Sommer" + "2026!x", []string{"secret", "type:picture", "work"}},
	} {
		if e, err := s.Get(id); err != nil || e.Read != want.read || e.Text != want.text || !reflect.DeepEqual(e.Tags, want.tags) {
			t.Errorf("picture %d after the change of format: read %v, text %q, tags %v, %v; want %+v", id, e.Read, e.Text, e.Tags, err, want)
		}
	}
	if e, err := s.Get(text.ID); err != nil || e.Kind != Text {
		t.Errorf("the empty text after the change of format: %+v %v", e, err)
	}
	// While nothing reads them, on a computer without a language to read
	// in, they stay from AIs; the reader finds them, the newest first.
	if got := forAIs(); !reflect.DeepEqual(got, []int64{read.ID}) {
		t.Errorf("after the change of format an AI's pictures are %v, want the one that was read", got)
	}
	if e, found, err := s.Unread(0); err != nil || !found || e.ID != fresh.ID {
		t.Errorf("the first to read: %v %v %v", e.ID, found, err)
	}
	if e, found, err := s.Unread(fresh.ID); err != nil || !found || e.ID != marked.ID {
		t.Errorf("the next to read: %v %v %v", e.ID, found, err)
	}
	// Once Windows reads again: what is written in the one makes it a
	// secret, and the one in which nothing is written has no text again.
	if e, err := s.SetText(login.ID, "user wojtek\npassword: "+"Sommer"+"2026!x"); err != nil || !e.Secret() || !reflect.DeepEqual(e.Tags, []string{"secret", "type:picture", "work"}) {
		t.Errorf("read at last: %v %v", e.Tags, err)
	}
	if e, err := s.SetText(blank.ID, ""); err != nil || !e.Read || e.Text != "" {
		t.Errorf("the blank one read again: %+v %v", e, err)
	}
	if got := forAIs(); !reflect.DeepEqual(got, []int64{read.ID, blank.ID}) {
		t.Errorf("after the reading an AI's pictures are %v", got)
	}
	// It happens once: the next opening leaves a picture without text read.
	reopen(0)
	if e, _ := s.Get(blank.ID); !e.Read {
		t.Error("a picture without text was made unread a second time")
	}

	// A history of a format before pictures had a text goes the same way
	// and arrives with all its pictures unread.
	if _, err := s.db.Exec(`ALTER TABLE entries DROP COLUMN html; ALTER TABLE entries DROP COLUMN rtf`); err != nil {
		t.Fatal(err)
	}
	reopen(2)
	if e, _ := s.Get(blank.ID); e.Read {
		t.Error("from format 2: a picture without text counts as read")
	}
	if e, _ := s.Get(read.ID); !e.Read || e.Text != "Rechnung 4711" {
		t.Errorf("from format 2: a read picture: %+v", e)
	}
}

func TestRichCopies(t *testing.T) {
	s, dir, _ := open(t)
	html, rtf := []byte("Version:0.9\r\nStartHTML:…<table><tr><td>Zebrastreifen</td></tr></table>"), []byte(`{\rtf1 Zebrastreifen}`)
	both := add(t, s, New{Content: "Zebra\tStreifen", HTML: html, RTF: rtf})
	one := add(t, s, New{Content: "only html", HTML: html})
	plain := add(t, s, New{Content: "plain"})
	shot := add(t, s, New{Kind: Picture, PNG: []byte("png"), Width: 8, Height: 8, HTML: html})
	for id, want := range map[int64][2][]byte{both.ID: {html, rtf}, one.ID: {html, nil}, plain.ID: {nil, nil}, shot.ID: {nil, nil}} {
		h, r, err := s.Rich(id)
		if err != nil || !bytes.Equal(h, want[0]) || !bytes.Equal(r, want[1]) || (h == nil) != (want[0] == nil) || (r == nil) != (want[1] == nil) {
			t.Errorf("entry %d: HTML %q, RTF %q, %v", id, h, r, err)
		}
	}
	if _, _, err := s.Rich(99); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such entry: %v", err)
	}
	// The list and the search go by the plain text: a word that is only in
	// the HTML finds nothing.
	if got := find(t, s, Filter{Query: q(t, "zebrastreifen")}); len(got) != 0 {
		t.Errorf("found by a word of its HTML: %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "streifen")}); !reflect.DeepEqual(got, []int64{both.ID}) {
		t.Errorf("found by a word of its text: %v", got)
	}
	// They are in the encrypted history, and nowhere else.
	s.Close()
	err := filepath.WalkDir(dir, func(full string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(full)
		if bytes.Contains(raw, []byte("Zebrastreifen")) {
			t.Errorf("%s holds the HTML or the RTF in the clear", full)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestATextOverTheLimitIsNotStored(t *testing.T) {
	s, _, _ := open(t)
	if _, err := s.Add(New{Kind: Text, Content: strings.Repeat("a", MaxText)}); err != nil {
		t.Errorf("a text of exactly 1 MB: %v", err)
	}
	// Counted in bytes: half a million two-byte letters fit, one more byte does not.
	if _, err := s.Add(New{Kind: Text, Content: strings.Repeat("ä", MaxText/2)}); err != nil {
		t.Errorf("1 MB of umlauts: %v", err)
	}
	if _, err := s.Add(New{Kind: Text, Content: strings.Repeat("ä", MaxText/2) + "a"}); !errors.Is(err, ErrTooLong) {
		t.Errorf("one byte over 1 MB: %v", err)
	}
	if got := find(t, s, Filter{}); len(got) != 2 {
		t.Errorf("%d entries, want the two that fit", len(got))
	}
}

func TestTakingTagsOff(t *testing.T) {
	s, _, _ := open(t)
	e := add(t, s, New{Content: "Rechnung 4711", App: "excel", Tags: []string{"invoice", "urgent"}})
	e, err := s.Untag(e.ID, []string{"#Invoice", "never-had"})
	if err != nil || !reflect.DeepEqual(e.Tags, []string{"app:excel", "type:text", "urgent"}) {
		t.Fatalf("untag: %v %v", e.Tags, err)
	}
	if got := find(t, s, Filter{Query: q(t, "#invoice")}); len(got) != 0 {
		t.Errorf("still found by the tag that came off: %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "invoice")}); len(got) != 0 {
		t.Errorf("still found by the tag's word: %v", got)
	}
	for _, fixed := range []string{"#app:excel", "type:text", "#TYPE:text"} {
		if _, err := s.Untag(e.ID, []string{"urgent", fixed}); err == nil {
			t.Errorf("%s came off", fixed)
		}
	}
	if got, _ := s.Get(e.ID); !reflect.DeepEqual(got.Tags, []string{"app:excel", "type:text", "urgent"}) {
		t.Errorf("a refused untag changed the tags: %v", got.Tags)
	}
	if _, err := s.Untag(99, []string{"x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such entry: %v", err)
	}

	// #secret comes off: the entry is found by its content again, and is
	// in the lists that leave secrets out.
	token := add(t, s, New{Kind: Classify("ghp_"+"16C7e42F292c6912E7710c838347Ae178B4a", false), Content: "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"})
	if !token.Secret() || len(find(t, s, Filter{Query: q(t, "ghp_16c7")})) != 0 {
		t.Fatalf("a token is a secret and not found by its content: %v", token.Tags)
	}
	token, err = s.Untag(token.ID, []string{"secret"})
	if err != nil || token.Secret() {
		t.Fatalf("untag #secret: %v %v", token.Tags, err)
	}
	if got := find(t, s, Filter{Query: q(t, "ghp_16c7"), HideSecret: true}); !reflect.DeepEqual(got, []int64{token.ID}) {
		t.Errorf("no secret any more, and found by its content: %v", got)
	}
	// A wrong #format: tag comes off too.
	js := add(t, s, New{Content: `{"name": "nclip", "step": 3}`})
	if js, err = s.Untag(js.ID, []string{"format:json"}); err != nil || !reflect.DeepEqual(js.Tags, []string{"type:text"}) {
		t.Errorf("untag #format:json: %v %v", js.Tags, err)
	}
}

func TestRetag(t *testing.T) {
	s, _, _ := open(t)
	e := add(t, s, New{Content: `{"name": "nclip", "step": 3}`, App: "code", Tags: []string{"invoice", "urgent"}})
	// Some go on and some come off, in one step; the rest is not touched.
	e, err := s.Retag(e.ID, []string{"Done", "#done", "urgent"}, []string{"#invoice", "never-had"})
	if err != nil || !reflect.DeepEqual(e.Tags, []string{"app:code", "done", "format:json", "type:text", "urgent"}) {
		t.Fatalf("retag: %v %v", e.Tags, err)
	}
	if got, _ := s.Get(e.ID); !reflect.DeepEqual(got.Tags, e.Tags) {
		t.Errorf("stored: %v", got.Tags)
	}
	if got := find(t, s, Filter{Query: q(t, "#invoice")}); len(got) != 0 {
		t.Errorf("still found by the tag that was taken off: %v", got)
	}
	// A tag that came onto the entry meanwhile is not in what is taken off,
	// and stays: here #secret, as a picture gets it when it is read.
	if _, err := s.Tag(e.ID, []string{"secret"}); err != nil {
		t.Fatal(err)
	}
	e, err = s.Retag(e.ID, []string{"paid"}, []string{"done"})
	if err != nil || !e.Secret() || !reflect.DeepEqual(e.Tags, []string{"app:code", "format:json", "paid", "secret", "type:text", "urgent"}) {
		t.Errorf("a tag that came meanwhile: %v %v", e.Tags, err)
	}
	if got := find(t, s, Filter{Query: q(t, "nclip")}); len(got) != 0 {
		t.Errorf("the secret's content is found: %v", got)
	}
	// #secret and a #format: come off when they are named; nothing to do is no error.
	e, err = s.Retag(e.ID, nil, []string{"secret", "format:json"})
	if err != nil || e.Secret() || !reflect.DeepEqual(e.Tags, []string{"app:code", "paid", "type:text", "urgent"}) || len(find(t, s, Filter{Query: q(t, "nclip")})) != 1 {
		t.Errorf("#secret and #format: off: %v %v", e.Tags, err)
	}
	if e, err = s.Retag(e.ID, nil, nil); err != nil || len(e.Tags) != 4 {
		t.Errorf("nothing to do: %v %v", e.Tags, err)
	}
	// What can't be a tag is not added, #app: and #type: don't come off, and
	// then nothing changes; a tag it has already is no error to add.
	for _, bad := range [][2][]string{{{"format:yaml"}, nil}, {{"two words"}, {"paid"}}, {{"type:picture"}, nil}, {{"app:word"}, nil},
		{{"new"}, {"type:text"}}, {nil, {"#app:code"}}} {
		if _, err := s.Retag(e.ID, bad[0], bad[1]); err == nil {
			t.Errorf("add %v, take off %v: taken", bad[0], bad[1])
		}
	}
	if got, _ := s.Get(e.ID); !reflect.DeepEqual(got.Tags, e.Tags) {
		t.Errorf("a refused change changed the tags: %v", got.Tags)
	}
	if e, err = s.Retag(e.ID, []string{"type:text", "paid"}, nil); err != nil || len(e.Tags) != 4 {
		t.Errorf("adding what it has: %v %v", e.Tags, err)
	}
	if _, err := s.Retag(999, []string{"x"}, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("an entry that is not there: %v", err)
	}
}

func TestFormatTags(t *testing.T) {
	s, _, _ := open(t)
	has := func(e Entry, tag string) bool {
		for _, t := range e.Tags {
			if t == tag {
				return true
			}
		}
		return false
	}
	js := add(t, s, New{Content: `{"name": "nclip", "step": 3}`})
	if !has(js, "format:json") || !has(js, "type:text") {
		t.Errorf("JSON: %v", js.Tags)
	}
	code := add(t, s, New{Content: "func main() {\n\tfmt.Println(\"hello\")\n}"})
	if !has(code, "format:go") {
		t.Errorf("Go: %v", code.Tags)
	}
	if got := find(t, s, Filter{Query: q(t, "#format:json")}); !reflect.DeepEqual(got, []int64{js.ID}) {
		t.Errorf("#format:json finds %v", got)
	}
	// Writing has no format, and neither has what is no text: a secret that
	// happens to be JSON is a secret.
	for _, n := range []New{
		{Content: "just words"},
		{Content: `{"api_key": "` + "0123456789abcdef0123" + `"}`},
		{Kind: File, Content: `C:\a.json`},
	} {
		if e := add(t, s, n); strings.Contains(strings.Join(e.Tags, " "), "format:") {
			t.Errorf("%q has a format: %v", n.Content, e.Tags)
		}
	}
	// The family is nclip's own: nobody gives such a tag, and it is not
	// offered among the tags people gave.
	if _, err := s.Tag(js.ID, []string{"format:yaml"}); err == nil {
		t.Error("#format:yaml was given by hand")
	}
	if _, err := s.Tag(js.ID, []string{"mine"}); err != nil {
		t.Fatal(err)
	}
	if tags, _ := s.Tags(); !reflect.DeepEqual(tags, []string{"mine", "secret"}) {
		t.Errorf("tags people gave: %v", tags)
	}
}

func TestTrash(t *testing.T) {
	s, dir, _ := open(t)
	keep := add(t, s, New{Content: "Rechnung behalten", Tags: []string{"invoice"}})
	gone := add(t, s, New{Content: "Rechnung wegwerfen", Tags: []string{"invoice", "old"}})
	shot := add(t, s, New{Kind: Picture, PNG: []byte("png"), Width: 8, Height: 8, Title: "Rechnung"})
	file := s.Path(shot)
	for _, id := range []int64{gone.ID, shot.ID} {
		if err := s.Trash(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Trash(99); !errors.Is(err, ErrNotFound) {
		t.Errorf("into the trash, an entry that is not there: %v", err)
	}

	// What is in the trash is in no list and no search but the trash's own.
	for name, f := range map[string]Filter{
		"the list": {}, "a word": {Query: q(t, "rechnung")}, "a tag": {Query: q(t, "#invoice")},
		"a copier": {Query: q(t, "@wojtek")}, "its number": {Query: q(t, "0x2 0x1")}, "for an AI": {HideSecret: true, HideUnread: true},
	} {
		if got := find(t, s, f); !reflect.DeepEqual(got, []int64{keep.ID}) {
			t.Errorf("%s finds %v, want only what is not in the trash", name, got)
		}
		f.Trash = true
		want := []int64{shot.ID, gone.ID}
		switch name {
		case "a tag", "its number", "for an AI":
			want = []int64{gone.ID} // the picture has no tag, another number, and was not read
		}
		if got := find(t, s, f); !reflect.DeepEqual(got, want) {
			t.Errorf("%s in the trash finds %v, want %v", name, got, want)
		}
	}
	// By its number an entry is found wherever it is, and says where.
	if e, err := s.Get(gone.ID); err != nil || !e.Trashed || !reflect.DeepEqual(e.Tags, []string{"invoice", "old", "type:text"}) {
		t.Errorf("an entry in the trash: %+v %v", e, err)
	}
	if e, err := s.Get(keep.ID); err != nil || e.Trashed {
		t.Errorf("an entry that is not: %+v %v", e, err)
	}
	// The tag of the trash is nobody's to see, give or take.
	if tags, _ := s.Tags(); !reflect.DeepEqual(tags, []string{"invoice", "old"}) {
		t.Errorf("the tags people gave: %v", tags)
	}
	if got := find(t, s, Filter{Query: q(t, "#trash"), Trash: true}); len(got) != 0 {
		t.Errorf("#trash finds %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "trash"), Trash: true}); len(got) != 0 {
		t.Errorf("the word trash finds %v", got)
	}
	for _, give := range []func() (Entry, error){
		func() (Entry, error) { return s.Tag(keep.ID, []string{"#trash"}) },
		func() (Entry, error) { return s.Retag(keep.ID, []string{"Trash"}, nil) },
	} {
		if _, err := give(); err == nil {
			t.Error("#trash was given by its name")
		}
	}
	if _, err := s.Add(New{At: day, Kind: Text, Content: "x", Tags: []string{"trash"}}); err == nil {
		t.Error("a copy came with #trash")
	}
	if e, err := s.Untag(gone.ID, []string{"#trash", "old"}); err != nil || !reflect.DeepEqual(e.Tags, []string{"invoice", "type:text"}) {
		t.Errorf("untagging in the trash: %v %v", e.Tags, err)
	}
	if e, _ := s.Get(gone.ID); !e.Trashed {
		t.Error("#trash was taken off by its name")
	}
	// Tagging and reading go on in the trash, and leave the entry there.
	if e, err := s.Retag(gone.ID, []string{"later"}, []string{"invoice"}); err != nil || !e.Trashed || !reflect.DeepEqual(e.Tags, []string{"later", "type:text"}) {
		t.Errorf("retagging in the trash: %+v %v", e, err)
	}
	if e, err := s.SetText(shot.ID, "Rechnung 4711"); err != nil || !e.Trashed || e.Text != "Rechnung 4711" {
		t.Errorf("a picture read in the trash: %+v %v", e, err)
	}
	// A new copy of what was thrown away is a new copy, with the tags the
	// content has, and not in the trash.
	again := add(t, s, New{Content: "Rechnung wegwerfen"})
	if again.Trashed || !reflect.DeepEqual(again.Tags, []string{"later", "type:text"}) {
		t.Errorf("a new copy of what is in the trash: %+v", again)
	}
	if got := find(t, s, Filter{}); !reflect.DeepEqual(got, []int64{again.ID, keep.ID}) {
		t.Errorf("the list with the new copy: %v", got)
	}

	// Back out of it, as it was; twice is no error.
	for range 2 {
		if err := s.Restore(gone.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Restore(99); !errors.Is(err, ErrNotFound) {
		t.Errorf("restoring an entry that is not there: %v", err)
	}
	if got := find(t, s, Filter{Query: q(t, "#later")}); !reflect.DeepEqual(got, []int64{again.ID, gone.ID}) {
		t.Errorf("after restoring, #later finds %v", got)
	}

	// Emptied, the trash takes its pictures along; what was put there after
	// the given time stays.
	if err := s.Trash(gone.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Empty(time.Now().Add(-time.Hour)); err != nil || n != 0 {
		t.Errorf("emptying what is older than an hour: %d %v", n, err)
	}
	if _, err := s.db.Exec(`UPDATE tags SET at = ? WHERE tag = 'trash' AND entry = ?`, time.Now().Add(-8*24*time.Hour).UnixMicro(), shot.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Empty(time.Now().Add(-7 * 24 * time.Hour)); err != nil || n != 1 {
		t.Errorf("emptying what is older than seven days: %d %v", n, err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("the picture's file after its entry was deleted from the trash: %v", err)
	}
	if months, _ := os.ReadDir(filepath.Join(dir, imagesDir)); len(months) != 0 {
		t.Errorf("the pictures' folder still has %v", months)
	}
	// Once more into the trash counts from the first time.
	var first, second int64
	s.db.QueryRow(`SELECT at FROM tags WHERE tag = 'trash' AND entry = ?`, gone.ID).Scan(&first)
	time.Sleep(2 * time.Millisecond)
	if err := s.Trash(gone.ID); err != nil {
		t.Fatal(err)
	}
	s.db.QueryRow(`SELECT at FROM tags WHERE tag = 'trash' AND entry = ?`, gone.ID).Scan(&second)
	if first == 0 || first != second {
		t.Errorf("in the trash since %d, and after a second time since %d", first, second)
	}
	if n, err := s.Empty(time.Time{}); err != nil || n != 1 {
		t.Errorf("emptying the trash: %d %v", n, err)
	}
	if got := find(t, s, Filter{Trash: true}); len(got) != 0 {
		t.Errorf("the emptied trash: %v", got)
	}
	if got := find(t, s, Filter{}); !reflect.DeepEqual(got, []int64{again.ID, keep.ID}) {
		t.Errorf("the list after the trash was emptied: %v", got)
	}
	// The number of what was deleted is not given again.
	if e := add(t, s, New{Content: "next"}); e.ID != again.ID+1 {
		t.Errorf("the next entry is %d", e.ID)
	}
}

func TestPins(t *testing.T) {
	s, _, _ := open(t)
	var ids []int64
	for _, c := range []string{"Adresse Blatzheim", "IBAN", "Telefon", "Adresse Chicago", "newest"} {
		ids = append(ids, add(t, s, New{Content: c}).ID)
	}
	pin := func(id int64) {
		t.Helper()
		if _, err := s.Tag(id, []string{"#pin"}); err != nil {
			t.Fatal(err)
		}
	}
	pin(ids[3])
	pin(ids[0])
	pin(ids[1])
	// The pins, the most recently pinned first; the rest without them; and
	// where nobody asks, every entry in its place.
	if got := find(t, s, Filter{Pins: PinsOnly, Limit: 100}); !reflect.DeepEqual(got, []int64{ids[1], ids[0], ids[3]}) {
		t.Errorf("the pins: %v", got)
	}
	if got := find(t, s, Filter{Pins: PinsOut}); !reflect.DeepEqual(got, []int64{ids[4], ids[2]}) {
		t.Errorf("all but the pins: %v", got)
	}
	if got := find(t, s, Filter{}); !reflect.DeepEqual(got, []int64{5, 4, 3, 2, 1}) {
		t.Errorf("the list as the command line shows it: %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "adresse"), Pins: PinsOnly}); !reflect.DeepEqual(got, []int64{ids[0], ids[3]}) {
		t.Errorf("the pins a search finds: %v", got)
	}
	if got := find(t, s, Filter{Query: q(t, "#pin")}); !reflect.DeepEqual(got, []int64{ids[3], ids[1], ids[0]}) {
		t.Errorf("#pin as a tag finds %v", got)
	}
	// Unpinned and pinned again, it is the most recent one.
	if _, err := s.Untag(ids[3], []string{"pin"}); err != nil {
		t.Fatal(err)
	}
	if got := find(t, s, Filter{Pins: PinsOnly}); !reflect.DeepEqual(got, []int64{ids[1], ids[0]}) {
		t.Errorf("the pins after one came off: %v", got)
	}
	pin(ids[3])
	pin(ids[0]) // has it already: its place stays
	if got := find(t, s, Filter{Pins: PinsOnly}); !reflect.DeepEqual(got, []int64{ids[3], ids[1], ids[0]}) {
		t.Errorf("the pins after one was pinned again: %v", got)
	}
	// A new copy of something pinned is not pinned by that.
	if e := add(t, s, New{Content: "IBAN"}); e.Pinned() {
		t.Errorf("a new copy of a pinned entry has %v", e.Tags)
	}
	// A pin in the trash is no pin of the list.
	if err := s.Trash(ids[1]); err != nil {
		t.Fatal(err)
	}
	if got := find(t, s, Filter{Pins: PinsOnly}); !reflect.DeepEqual(got, []int64{ids[3], ids[0]}) {
		t.Errorf("the pins with one in the trash: %v", got)
	}
}

func TestExpire(t *testing.T) {
	s, _, _ := open(t)
	old := func(n New, days int) Entry {
		n.At = day.Add(-time.Duration(days) * 24 * time.Hour)
		return add(t, s, n)
	}
	ancient := old(New{Content: "ancient"}, 100)
	pinned := old(New{Content: "ancient and pinned", Tags: []string{"pin"}}, 100)
	kept := old(New{Content: "ancient and kept", Tags: []string{"keep"}}, 99)
	thrown := old(New{Content: "ancient and in the trash"}, 98)
	shot := old(New{Kind: Picture, PNG: []byte("png"), Width: 8, Height: 8}, 31)
	recent := old(New{Content: "recent"}, 29)
	if err := s.Trash(thrown.ID); err != nil {
		t.Fatal(err)
	}
	file := s.Path(shot)
	if n, err := s.Expire(day.Add(-30 * 24 * time.Hour)); err != nil || n != 2 {
		t.Fatalf("expiring what is older than thirty days: %d %v", n, err)
	}
	// #keep is about time alone: the entry is where its time puts it, among
	// the others, and it is no pin.
	if got := find(t, s, Filter{}); !reflect.DeepEqual(got, []int64{recent.ID, kept.ID, pinned.ID}) {
		t.Errorf("what is left: %v, without %d", got, ancient.ID)
	}
	if got := find(t, s, Filter{Pins: PinsOnly}); !reflect.DeepEqual(got, []int64{pinned.ID}) {
		t.Errorf("the pins: %v", got)
	}
	if got := find(t, s, Filter{Trash: true}); !reflect.DeepEqual(got, []int64{thrown.ID}) {
		t.Errorf("the trash is emptied by hand, and has %v", got)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("an expired picture's file: %v", err)
	}

	// A new copy of what is kept takes its other tags, and not #keep: copied
	// again and again, it is still one kept entry, and the copies go when
	// their time is up.
	if _, err := s.Tag(kept.ID, []string{"mem-home"}); err != nil {
		t.Fatal(err)
	}
	again := old(New{Content: "ancient and kept"}, 40)
	if !reflect.DeepEqual(again.Tags, []string{"mem-home", "type:text"}) {
		t.Errorf("a new copy of a kept entry has %v", again.Tags)
	}
	if n, err := s.Expire(day.Add(-30 * 24 * time.Hour)); err != nil || n != 1 {
		t.Fatalf("expiring the copy: %d %v", n, err)
	}
	if got := find(t, s, Filter{Query: q(t, "#mem-home")}); !reflect.DeepEqual(got, []int64{kept.ID}) {
		t.Errorf("the kept entry after its copy went: %v", got)
	}
	// It is no lock: the trash takes it, emptying the trash deletes it, and
	// so does a delete.
	if err := s.Trash(kept.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Empty(time.Time{}); err != nil || n != 2 {
		t.Fatalf("emptying the trash with a kept entry in it: %d %v", n, err)
	}
	if _, err := s.Get(kept.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a kept entry after the trash was emptied: %v", err)
	}
	other := old(New{Content: "kept, then deleted", Tags: []string{"keep"}}, 50)
	if err := s.Delete(other.ID); err != nil {
		t.Errorf("deleting a kept entry: %v", err)
	}
	// Taken off, the entry goes with the next round.
	last := old(New{Content: "kept for a while", Tags: []string{"keep"}}, 50)
	if _, err := s.Untag(last.ID, []string{"keep"}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Expire(day.Add(-30 * 24 * time.Hour)); err != nil || n != 1 {
		t.Fatalf("expiring an entry that is not kept any more: %d %v", n, err)
	}
}

// The history is not the sweep's alone: nclip and nclipd go on working with
// it while entries are deleted for their age or the trash is emptied. An
// entry that was picked and then, before its turn came, got #keep or #pin,
// went to the trash or came back from it, stays. A trigger does that here to
// the later entries at the moment the first one is deleted, which is after
// all of them were picked.
func TestWhatChangedAfterItWasPickedStays(t *testing.T) {
	s, _, _ := open(t)
	old := func(n New) Entry {
		t.Helper()
		n.At = day.Add(-100 * 24 * time.Hour)
		return add(t, s, n)
	}
	// whenGone has the history do something the moment an entry is deleted.
	whenGone := func(e Entry, do string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(`DROP TRIGGER IF EXISTS meanwhile`); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec(fmt.Sprintf(`CREATE TRIGGER meanwhile AFTER DELETE ON entries WHEN old.id = %d BEGIN `+do+` END`, append([]any{e.ID}, args...)...)); err != nil {
			t.Fatal(err)
		}
	}
	there := func(e Entry, tag string) {
		t.Helper()
		got, err := s.Get(e.ID)
		if err != nil {
			t.Errorf("an entry that got #%s after it was picked: %v", tag, err)
		} else if !slices.Contains(got.Tags, tag) {
			t.Errorf("it has no #%s: %v", tag, got.Tags)
		}
	}

	first := old(New{Content: "the first to go"})
	kept := old(New{Kind: Picture, PNG: []byte("png"), Width: 8, Height: 8})
	pinned := old(New{Content: "pinned meanwhile"})
	thrown := old(New{Content: "thrown away meanwhile"})
	last := old(New{Content: "the last to go"})
	whenGone(first, `INSERT INTO tags(tag, entry, at) VALUES('%s', %d, 1), ('%s', %d, 1), ('%s', %d, 1);`,
		KeepTag, kept.ID, PinTag, pinned.ID, trashTag, thrown.ID)
	if n, err := s.Expire(day.Add(-30 * 24 * time.Hour)); err != nil || n != 2 {
		t.Fatalf("expiring five entries, three of them changed meanwhile: %d %v", n, err)
	}
	there(kept, KeepTag)
	there(pinned, PinTag)
	if got := find(t, s, Filter{Trash: true}); !reflect.DeepEqual(got, []int64{thrown.ID}) {
		t.Errorf("the trash after the round: %v", got)
	}
	if _, err := os.Stat(s.Path(kept)); err != nil {
		t.Errorf("the picture of an entry that stays: %v", err)
	}
	for _, e := range []Entry{first, last} {
		if _, err := s.Get(e.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("entry %d was picked and nothing changed, and it is still there: %v", e.ID, err)
		}
	}

	// The trash: one entry is restored while it is emptied.
	a, back, c := old(New{Content: "trash a"}), old(New{Content: "restored meanwhile"}), old(New{Content: "trash c"})
	for _, e := range []Entry{a, back, c} {
		if err := s.Trash(e.ID); err != nil {
			t.Fatal(err)
		}
	}
	whenGone(a, `DELETE FROM tags WHERE tag = '%s' AND entry = %d;`, trashTag, back.ID)
	if n, err := s.Empty(time.Time{}); err != nil || n != 3 { // a, c, and the one thrown away above
		t.Fatalf("emptying the trash while one entry is restored: %d %v", n, err)
	}
	if got := find(t, s, Filter{Query: query.Query{Numbers: []int64{back.ID}}}); !reflect.DeepEqual(got, []int64{back.ID}) {
		t.Errorf("the restored entry: %v", got)
	}

	// Emptied of what has been there for a while: an entry that was restored
	// and thrown away again meanwhile has not been.
	a, again := old(New{Content: "trash d"}), old(New{Content: "thrown away again"})
	for _, e := range []Entry{a, again} {
		if err := s.Trash(e.ID); err != nil {
			t.Fatal(err)
		}
	}
	before := time.Now().Add(time.Hour)
	whenGone(a, `UPDATE tags SET at = %d WHERE tag = '%s' AND entry = %d;`, before.Add(time.Hour).UnixMicro(), trashTag, again.ID)
	if n, err := s.Empty(before); err != nil || n != 1 {
		t.Fatalf("emptying the trash of what is old in it: %d %v", n, err)
	}
	if got := find(t, s, Filter{Trash: true}); !reflect.DeepEqual(got, []int64{again.ID}) {
		t.Errorf("the trash afterwards: %v", got)
	}

	// A delete that someone asked for takes an entry whatever its tags, and
	// its picture.
	file := s.Path(kept)
	for _, e := range []Entry{kept, pinned} {
		if err := s.Delete(e.ID); err != nil {
			t.Errorf("deleting entry %d: %v", e.ID, err)
		}
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a deleted picture's file: %v", err)
	}
	if err := s.Delete(kept.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting what is gone: %v", err)
	}
}
