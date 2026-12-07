package popup

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/store"
)

var now = time.Date(2026, 12, 2, 18, 21, 30, 0, time.Local)

func open(t *testing.T) (*Model, *store.Store) {
	t.Helper()
	s, err := store.Open(t.TempDir(), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return &Model{Store: s, Now: func() time.Time { return now }}, s
}

func add(t *testing.T, s *store.Store, n store.New) store.Entry {
	t.Helper()
	if n.Kind == "" {
		n.Kind = store.Classify(n.Content, n.Secret)
	}
	if n.Copier == "" {
		n.Copier = "wojtek-work"
	}
	if n.At.IsZero() {
		n.At = now.Add(-time.Minute)
	}
	e, err := s.Add(n)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func numbers(m *Model) (ids []int64) {
	for _, e := range m.Entries {
		ids = append(ids, e.ID)
	}
	return ids
}

func TestSearchAndSelection(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "Rechnung Müller GmbH\nBetrag 120 EUR\nfällig 2026-12-15", App: "acrobat", Title: "Rechnung-4711.pdf", At: time.Date(2026, 12, 2, 9, 5, 7, 0, time.Local)}) // 1
	add(t, s, store.New{Content: "https://github.com/wjk22/neo-clipboard", App: "firefox"})                                                                                                  // 2
	add(t, s, store.New{Content: "error: connection refused", Copier: "kowalski", App: "nclip", Tags: []string{"error"}})                                                                    // 3
	add(t, s, store.New{Kind: store.Picture, PNG: []byte("png"), Width: 1280, Height: 400, App: "snippingtool", Title: "Tasks – Roundtable"})                                                // 4
	add(t, s, store.New{Kind: store.File, Content: "C:\\Users\\wjk\\a.pdf\nC:\\Users\\wjk\\b.pdf", App: "explorer", Copier: "wojtek-private"})                                               // 5

	m.Open([]string{"wojtek-work", "wojtek-private"})
	if got := numbers(m); !reflect.DeepEqual(got, []int64{5, 4, 3, 2, 1}) || m.Selected != 0 || m.Mode != List {
		t.Fatalf("opened with %v, selected %d", got, m.Selected)
	}
	for query, want := range map[string][]int64{
		"rechn":                               {1},
		"#error":                              {3},
		"@kowalski":                           {3},
		"@wojtek":                             {5, 4, 2, 1},
		"0x2 0x4":                             {4, 2},
		"@!today #type:picture":               {4},
		"/p":                                  {4}, // the short words for the types
		"/l":                                  {2},
		"/f":                                  {5},
		"/t":                                  {3, 1},
		"/s":                                  nil,
		"/t rechn":                            {1}, // with every other term
		"conn /t @kowalski":                   {3},
		"/l github @!today":                   {2},
		"/p /l":                               nil, // every term must hold
		"/x":                                  nil, // no such word: a word to search for
		"@!2026-12-02t09:05":                  {1}, // the T of a date and time, typed in lower case
		"@!2026-12-02t09:04/2026-12-02t09:05": {1},
		"nothinglikethis":                     nil,
	} {
		m.SetQuery(query)
		if got := numbers(m); !reflect.DeepEqual(got, want) || m.Note != "" {
			t.Errorf("%q lists %v (%s), want %v", query, got, m.Note, want)
		}
	}
	// A query that can't be read yet keeps the list and says why.
	m.SetQuery("rechn")
	m.SetQuery("rechn @!")
	if got := numbers(m); !reflect.DeepEqual(got, []int64{1}) || !strings.Contains(m.Note, "@!") {
		t.Errorf("while typing a date: %v, %q", got, m.Note)
	}
	m.SetQuery("rechn @!today")
	if m.Note != "" || len(m.Entries) != 1 {
		t.Errorf("the date finished: %v, %q", numbers(m), m.Note)
	}

	m.SetQuery("")
	m.Move(1)
	m.Move(1)
	if e, ok := m.Current(); !ok || e.ID != 3 {
		t.Errorf("two down: %v", e.ID)
	}
	m.Move(100)
	if e, _ := m.Current(); e.ID != 1 {
		t.Errorf("down past the end: %v", e.ID)
	}
	m.Move(-100)
	if e, _ := m.Current(); e.ID != 5 {
		t.Errorf("up past the start: %v", e.ID)
	}
	m.SetQuery("nothinglikethis")
	if _, ok := m.Current(); ok {
		t.Error("an empty list has a selected entry")
	}
	m.Move(1)
	m.Command('P')
	if m.Mode != List {
		t.Error("a command ran on an empty list")
	}

	// The lines of the two views.
	m.SetQuery("")
	lines := map[int64]string{}
	for _, e := range m.Entries {
		lines[e.ID] = m.Line(e)
	}
	if lines[1] != "Rechnung Müller GmbH Betrag 120 EUR fällig 2026-12-15" || lines[4] != "Tasks – Roundtable · 1280×400" || lines[5] != `C:\Users\wjk\a.pdf (+1 more)` {
		t.Errorf("lines: %v", lines)
	}
	first := m.Entries[4]
	if first.KindLabel() != "text:3" || When(first) != "2026-12-02 09:05" || store.Number(first.ID) != "00001" {
		t.Errorf("right column: %s %s %s", store.Number(first.ID), first.KindLabel(), When(first))
	}
	if got := TagLine(m.Entries[2]); got != "#error #app:nclip" {
		t.Errorf("tag line: %q", got)
	}
}

func TestReadsOnAsTheSelectionMoves(t *testing.T) {
	m, s := open(t)
	for i := 0; i < 450; i++ {
		add(t, s, store.New{Content: fmt.Sprint("entry ", i)})
	}
	m.Open(nil)
	if len(m.Entries) != 200 {
		t.Fatalf("opened with %d entries", len(m.Entries))
	}
	m.Move(100)
	if len(m.Entries) != 200 {
		t.Errorf("read on too early: %d", len(m.Entries))
	}
	m.Move(60)
	if len(m.Entries) != 400 || m.Entries[399].ID != 51 {
		t.Errorf("after moving near the end: %d entries", len(m.Entries))
	}
	m.Move(1000)
	m.Move(1000)
	if e, _ := m.Current(); len(m.Entries) != 450 || e.ID != 1 {
		t.Errorf("at the end: %d entries, selected %d", len(m.Entries), e.ID)
	}
	// With a search too.
	m.SetQuery("entry")
	m.Move(199)
	if len(m.Entries) != 400 {
		t.Errorf("a search read on to %d", len(m.Entries))
	}
}

func TestViewsAndModes(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "one"})
	add(t, s, store.New{Content: "two"})
	m.Open(nil)
	if m.Columns {
		t.Error("starts in columns")
	}
	m.ToggleView()
	m.Open(nil) // the view stays for the next use
	if !m.Columns {
		t.Error("the view was forgotten")
	}
	m.Command('P')
	if m.Mode != Preview {
		t.Fatal("P didn't preview")
	}
	m.Move(1) // the arrows flip through the entries
	if e, _ := m.Current(); e.ID != 1 || m.Mode != Preview {
		t.Errorf("flipping: entry %d, mode %d", e.ID, m.Mode)
	}
	m.Command('D')
	if m.Mode != Details {
		t.Error("D from the preview")
	}
	if m.Escape() || m.Mode != List {
		t.Error("Esc from the details should go back to the list")
	}
	m.Command('P')
	m.Command('P')
	if m.Mode != List {
		t.Error("a second P should go back")
	}
	if !m.Escape() {
		t.Error("Esc on the list should hide the popup")
	}
	m.Command('D')
	m.Open(nil)
	if m.Mode != List {
		t.Error("opened in the mode it was left in")
	}
}

func TestPersonas(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "work", Copier: "wojtek-work"})       // 1
	add(t, s, store.New{Content: "private", Copier: "wojtek-private"}) // 2
	add(t, s, store.New{Content: "from an AI", Copier: "kowalski"})    // 3
	personas := []string{"wojtek-work", "wojtek-private"}
	m.Open(personas)
	var seen []string
	for i := 0; i < 4; i++ {
		seen = append(seen, fmt.Sprint(m.Persona, numbers(m)))
		m.CyclePersona()
	}
	if want := []string{"[3 2 1]", "wojtek-work[1]", "wojtek-private[2]", "[3 2 1]"}; !reflect.DeepEqual(seen, want) {
		t.Errorf("cycling: %q", seen)
	}
	// After a round the list is everyone's, and new copies stay the last
	// persona's.
	m.CyclePersona()
	m.CyclePersona()
	if m.Persona != "" || m.Active != "wojtek-private" {
		t.Errorf("after the round: lists %q, copies as %q", m.Persona, m.Active)
	}
	// The tray's menu changes whose new copies are. A list of everyone's
	// stays; a list of one persona's follows.
	m.SetActive("wojtek-work")
	if m.Persona != "" || m.Active != "wojtek-work" || len(m.Entries) != 3 {
		t.Errorf("the tray chose while all were listed: lists %q, copies as %q", m.Persona, m.Active)
	}
	m.CyclePersona()
	m.SetActive("wojtek-private")
	if m.Persona != "wojtek-private" || !reflect.DeepEqual(numbers(m), []int64{2}) {
		t.Errorf("the tray chose while one was listed: lists %q, %v", m.Persona, numbers(m))
	}
	// The persona stays out of the search field and holds while searching.
	m.SetQuery("work")
	if m.Query != "work" || len(m.Entries) != 0 {
		t.Errorf("searching inside a persona: %q finds %v", m.Query, numbers(m))
	}
	// A persona that left the config is no longer chosen.
	m.Open([]string{"wojtek-work"})
	if m.Persona != "" || len(m.Entries) != 3 {
		t.Errorf("after the persona was removed: %q, %v", m.Persona, numbers(m))
	}
}

func TestSecrets(t *testing.T) {
	m, s := open(t)
	token := "ghp_" + "16C7e42F292c6912E7710c838347Ae178B4a"
	add(t, s, store.New{Content: token})
	add(t, s, store.New{Content: "no secret"})
	m.Open(nil)
	m.Move(1)
	e, _ := m.Current()
	// Masked: its first three characters, eight stars, its last two.
	const masked = "ghp********4a"
	if m.Line(e) != masked || m.Text(e) != masked {
		t.Errorf("a secret shows as %q", m.Line(e))
	}
	m.Command('V')
	if m.Line(e) != token || m.Text(e) != token {
		t.Errorf("viewed: %q", m.Line(e))
	}
	m.Command('P') // in the panel too
	if m.Text(e) != token {
		t.Error("the preview hides a secret that is viewed")
	}
	m.Command('V')
	if m.Text(e) != masked {
		t.Error("a second V should hide it again")
	}
	// It is shown until the selection moves: back on it, it is hidden.
	m.Command('V')
	m.Move(-1)
	if m.Line(e) != masked {
		t.Error("shown after the selection moved on")
	}
	m.Move(1)
	if m.Line(e) != masked {
		t.Error("shown again when the selection came back")
	}
	// A list that is read anew with the same entry selected leaves it shown;
	// another search hides it.
	m.Command('V')
	m.refresh()
	if m.Line(e) != token {
		t.Error("hidden by a list read anew around it")
	}
	m.SetQuery("#type:secret")
	m.SetQuery("")
	if m.Line(e) != masked {
		t.Error("shown after another search")
	}
	m.Move(1)
	m.Command('V')
	m.Open(nil)
	if m.Line(e) != masked {
		t.Error("shown for longer than one use of the popup")
	}
	m.Command('V')
	if !strings.Contains(m.Note, "none") {
		t.Errorf("V on an ordinary entry: %q", m.Note)
	}
	// Shift+R was the key for it once: it says which key is.
	m.Command('R')
	if !strings.Contains(m.Note, "Shift+V") {
		t.Errorf("R on the list: %q", m.Note)
	}
	// What is pasted is the entry itself, never the masked form.
	m.Move(1)
	if e, _ := m.Current(); e.Content != token {
		t.Error("the selected entry lost its content")
	}
}

func TestTagging(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "a", Tags: []string{"invoice", "inbox"}})
	add(t, s, store.New{Content: "b", Tags: []string{"invoice"}})
	add(t, s, store.New{Content: "c", Tags: []string{"error"}})
	add(t, s, store.New{Content: "the one to tag", Tags: []string{"inbox"}}) // 4
	m.Open(nil)
	m.Command('T')
	if m.Mode != Tagging {
		t.Fatal("T didn't open the tag line")
	}
	// The line has the entry's own tags, and not its #type:.
	if m.Tag != "#inbox " {
		t.Errorf("the tag line opened with %q", m.Tag)
	}
	if rest, offers := m.Completion(); rest != "" || offers != nil {
		t.Errorf("offers before anything is typed: %q %v", rest, offers)
	}
	m.SetTag("#inbox In")
	// The most used first; a tag that is in the line is not offered.
	if rest, offers := m.Completion(); rest != "voice" || !reflect.DeepEqual(offers, []string{"invoice"}) {
		t.Errorf("in → %q %v", rest, offers)
	}
	// One that was deleted from the line is offered again.
	m.SetTag("in")
	if _, offers := m.Completion(); !reflect.DeepEqual(offers, []string{"inbox", "invoice"}) {
		t.Errorf("in, with #inbox deleted → %v", offers)
	}
	m.SetTag("#inbox In")
	m.Complete()
	if m.Tag != "#inbox invoice" {
		t.Errorf("completed to %q", m.Tag)
	}
	m.SetTag("#inbox invoice #e")
	if rest, _ := m.Completion(); rest != "rror" {
		t.Errorf("second word → %q", rest)
	}
	m.SetTag("#inbox invoice #newtag ")
	if rest, _ := m.Completion(); rest != "" {
		t.Errorf("after a space → %q", rest)
	}
	m.SetTag("#inbox invoice #newtag")
	m.ApplyTag()
	e, _ := m.Current()
	if m.Mode != List || !reflect.DeepEqual(e.Tags, []string{"inbox", "invoice", "newtag", "type:text"}) {
		t.Errorf("after tagging: mode %d, tags %v", m.Mode, e.Tags)
	}
	m.SetQuery("#newtag")
	if got := numbers(m); !reflect.DeepEqual(got, []int64{4}) {
		t.Errorf("#newtag finds %v", got)
	}
	// From the preview, the tag line returns to the preview; Esc cancels.
	m.Command('P')
	m.Command('T')
	m.SetTag("dropped")
	if m.Escape() || m.Mode != Preview {
		t.Error("Esc on the tag line should return to the preview")
	}
	m.Command('T')
	if m.Tag != "#inbox #invoice #newtag " {
		t.Errorf("the tag line opened with %q after Esc", m.Tag)
	}
	m.SetTag("#inbox #invoice #newtag app:evil")
	m.ApplyTag()
	if m.Mode != Tagging || !strings.Contains(m.Note, "#app:") {
		t.Errorf("a reserved tag: mode %d, %q", m.Mode, m.Note)
	}
	// A tag deleted from the line comes off; the others stay, and the
	// entry is no longer found by the one that went.
	m.SetTag("#inbox  #newtag")
	m.ApplyTag()
	if e, _ := m.Current(); m.Mode != Preview || !reflect.DeepEqual(e.Tags, []string{"inbox", "newtag", "type:text"}) {
		t.Errorf("after deleting a tag from the line: mode %d, tags %v", m.Mode, e.Tags)
	}
	m.SetQuery("#invoice")
	if got := numbers(m); !reflect.DeepEqual(got, []int64{2, 1}) {
		t.Errorf("#invoice still finds %v, want the two others", got)
	}
	m.SetQuery("the")
	// An emptied line takes all of them off.
	m.Command('T')
	m.SetTag("")
	m.ApplyTag()
	if e, _ := m.Current(); m.Mode != Preview || !reflect.DeepEqual(e.Tags, []string{"type:text"}) {
		t.Errorf("after emptying the line: mode %d, tags %v", m.Mode, e.Tags)
	}
	// Tagging something #secret masks it at once.
	m.Escape()
	m.Command('T')
	m.SetTag("secret")
	m.ApplyTag()
	if e, _ := m.Current(); !strings.Contains(m.Line(e), "********") || m.Line(e) == e.Content {
		t.Errorf("after #secret: %q", m.Line(e))
	}
	// And taking #secret out of the line shows it again.
	m.Command('T')
	if m.Tag != "#secret " {
		t.Errorf("the tag line of a secret opened with %q", m.Tag)
	}
	m.SetTag("")
	m.ApplyTag()
	if e, _ := m.Current(); e.Secret() || m.Line(e) != "the one to tag" {
		t.Errorf("after taking #secret off: %v, %q", e.Tags, m.Line(e))
	}
}

// The tag line is an edit of the tags it showed. A picture can be read while
// the popup is up, and found to hold a secret: that #secret was never in
// the line, and saving the line does not take it off.
func TestTagLineKeepsWhatCameMeanwhile(t *testing.T) {
	m, s := open(t)
	shot := add(t, s, store.New{Kind: store.Picture, PNG: []byte("png"), Width: 8, Height: 8, Title: "Login", Tags: []string{"inbox"}})
	forAIs := func() int {
		found, err := s.Find(store.Filter{HideSecret: true})
		if err != nil {
			t.Fatal(err)
		}
		return len(found)
	}
	secret := func() bool { e, _ := s.Get(shot.ID); return e.Secret() }
	m.Open(nil)
	if e, _ := m.Current(); e.Secret() || forAIs() != 1 {
		t.Fatal("the picture is a secret before it was read")
	}

	// Read after the list came up, before the line opens: the line shows
	// the tags of now, the list's entry is the one of now, and a line
	// saved as it is, or with another tag, leaves #secret on.
	if _, err := s.SetText(shot.ID, "user wojtek\npassword: "+"Sommer"+"2026!x"); err != nil || !secret() {
		t.Fatalf("reading it made no secret of it: %v", err)
	}
	m.Command('T')
	if e, _ := m.Current(); m.Tag != "#inbox #secret " || !e.Secret() {
		t.Errorf("the line opened with %q, the list's entry a secret: %v", m.Tag, e.Secret())
	}
	m.ApplyTag()
	m.Command('T')
	m.SetTag("#inbox #secret #work")
	m.ApplyTag()
	if e, _ := m.Current(); !secret() || forAIs() != 0 || !reflect.DeepEqual(e.Tags, []string{"inbox", "secret", "type:picture", "work"}) {
		t.Errorf("after saving the line: secret %v, %d entries for AIs, tags %v", secret(), forAIs(), e.Tags)
	}
	// Deleted from the line where it was shown, #secret does come off.
	m.Command('T')
	m.SetTag("#inbox #work")
	m.ApplyTag()
	if secret() || forAIs() != 1 {
		t.Errorf("#secret deleted from the line: secret %v, %d entries for AIs", secret(), forAIs())
	}

	// Tagged while the line is open: the line never showed it. Whatever is
	// done in the line, a tag added, one deleted, all of them deleted, it
	// stays, and so does any other tag that came meanwhile.
	for _, line := range []string{"#inbox #work #more", "#inbox", ""} {
		m.Command('T')
		if _, err := s.Tag(shot.ID, []string{"secret", "elsewhere"}); err != nil {
			t.Fatal(err)
		}
		m.SetTag(line)
		m.ApplyTag()
		e, _ := m.Current()
		if m.Mode != List || !secret() || forAIs() != 0 || !slices.Contains(e.Tags, "elsewhere") || !e.Secret() {
			t.Errorf("line %q saved over a #secret that came meanwhile: mode %d, secret %v, %d entries for AIs, tags %v", line, m.Mode, secret(), forAIs(), e.Tags)
		}
		if _, err := s.Untag(shot.ID, []string{"secret", "elsewhere"}); err != nil {
			t.Fatal(err)
		}
	}
	if e, _ := s.Get(shot.ID); !reflect.DeepEqual(e.Tags, []string{"type:picture"}) {
		t.Errorf("at the end: %v", e.Tags)
	}

	// An entry that was deleted meanwhile: the line does not open, and one
	// that is open says so and stays.
	m.Command('T')
	if err := s.Delete(shot.ID); err != nil {
		t.Fatal(err)
	}
	m.SetTag("#late")
	m.ApplyTag()
	if m.Mode != Tagging || !strings.Contains(m.Note, "no longer in the history") {
		t.Errorf("saving for a deleted entry: mode %d, %q", m.Mode, m.Note)
	}
	m.Escape()
	m.Command('T')
	if m.Mode == Tagging || !strings.Contains(m.Note, "no longer in the history") {
		t.Errorf("the line for a deleted entry: mode %d, %q", m.Mode, m.Note)
	}
}

func TestDetails(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "Rechnung Müller\nBetrag 120 €\nfällig", App: "acrobat", Title: "Rechnung-4711.pdf", At: time.Date(2026, 12, 2, 9, 5, 7, 0, time.Local), Tags: []string{"invoice"}})
	pic := add(t, s, store.New{Kind: store.Picture, PNG: make([]byte, 2500), Width: 1280, Height: 400, App: "snippingtool", Title: "Tasks"})
	add(t, s, store.New{Kind: store.File, Content: "C:\\a.pdf\nC:\\b.pdf", App: "explorer"})
	m.Open(nil)
	show := func(e store.Entry) string {
		var b strings.Builder
		for _, d := range m.Details(e) {
			fmt.Fprintf(&b, "%s=%s\n", d.Name, d.Value)
		}
		return b.String()
	}
	if got, want := show(m.Entries[2]), "Number=00001\nType=text\nCopied=2026-12-02 09:05:07\nApp=#app:acrobat\nWindow=Rechnung-4711.pdf\n"+
		"Size=35 characters, 3 lines\nWho=@wojtek-work\nTags=#app:acrobat #invoice #type:text\n"; got != want {
		t.Errorf("text:\n%s", got)
	}
	if got := show(m.Entries[1]); !strings.Contains(got, "Size=1280×400 pixels, 2 KB\nPath="+s.Path(pic)+"\n") {
		t.Errorf("picture:\n%s", got)
	}
	if got := show(m.Entries[0]); !strings.Contains(got, "Size=2 files\nPath=C:\\a.pdf\n=C:\\b.pdf\n") {
		t.Errorf("files:\n%s", got)
	}
}

func TestMarks(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "Rechnung Müller GmbH\nBetrag 120 EUR", Title: "Rechnung-4711.pdf", Tags: []string{"invoice", "inbox"}})
	m.Open(nil)
	if got := m.Marks("Rechnung Müller GmbH"); got != nil {
		t.Errorf("no search marks %v", got)
	}

	// A word of the search is marked where it starts a word, whatever its
	// capitals and accents, and not inside a word.
	m.SetQuery("rech mull 12")
	if len(m.Entries) != 1 {
		t.Fatalf("found %d entries", len(m.Entries))
	}
	for text, want := range map[string][]Mark{
		"Rechnung Müller GmbH Betrag 120 EUR": {{0, 4}, {9, 13}, {28, 30}},
		"Abrechnung, Vermüller, 312":          nil,
		"RECHNUNG-4711.pdf (müller)":         {{0, 4}, {19, 24}}, // the accent as a mark of its own belongs to its letter
		"":                                    nil,
	} {
		if got := m.Marks(text); !reflect.DeepEqual(got, want) {
			t.Errorf("Marks(%q) = %v, want %v", text, got, want)
		}
	}

	// Of two words that start alike the longer is marked; a word with signs
	// in it is looked for by its parts.
	m.SetQuery("re rechnung-47")
	if got := m.Marks("Rechnung-4711.pdf, Rest"); !reflect.DeepEqual(got, []Mark{{0, 8}, {9, 11}, {19, 21}}) {
		t.Errorf("marks %v", got)
	}

	// A tag named with its # is marked whole in the line of tags, a word
	// where it starts one.
	m.SetQuery("#inbox inv")
	if len(m.Entries) != 1 {
		t.Fatalf("found %d entries", len(m.Entries))
	}
	if got := m.TagMarks("#inbox #invoice #app:chrome"); !reflect.DeepEqual(got, []Mark{{0, 6}, {8, 11}}) {
		t.Errorf("tag marks %v", got)
	}
	m.SetQuery("#inbox in")
	if got := m.TagMarks("#inbox #invoice"); !reflect.DeepEqual(got, []Mark{{0, 6}, {8, 10}}) {
		t.Errorf("tag marks %v", got)
	}

	// A search that can't be read yet leaves the list, and its marks.
	m.SetQuery("#inbox in @!2026-13")
	if m.Note == "" || !reflect.DeepEqual(m.Marks("in"), []Mark{{0, 2}}) {
		t.Errorf("note %q, marks %v", m.Note, m.Marks("in"))
	}
	m.Open(nil)
	if got := m.TagMarks("#inbox"); got != nil {
		t.Errorf("opened anew, marks %v", got)
	}
}

// The panel's window: beside the popup, in the room there is, and where it
// was moved to.
func TestPanelPlace(t *testing.T) {
	work := image.Rect(0, 0, 2560, 1400) // one screen, its taskbar below
	const dpi = 96
	var p Place
	// On the right of the popup, their upper edges in line. The room there
	// is the largest the panel gets: the popup stays in view.
	list := image.Rect(300, 200, 1260, 878)
	if got := p.Most(list, work, dpi); got != image.Pt(1292, 1400) {
		t.Errorf("the largest panel right of the popup: %v", got)
	}
	if got := p.Beside(list, work, image.Pt(900, 400), dpi); got != image.Rect(1268, 200, 2168, 600) {
		t.Errorf("with room on the right: %v", got)
	}
	// A picture larger than that room is made to fit it; here it has asked
	// for more than it may.
	if got := p.Beside(list, work, image.Pt(9000, 9000), dpi); got != image.Rect(1268, 0, 2560, 1400) {
		t.Errorf("a panel that wants everything: %v", got)
	}
	// More room on the left: on the left, up to the popup's edge.
	list = image.Rect(1500, 200, 2460, 878)
	if got := p.Most(list, work, dpi); got != image.Pt(1492, 1400) {
		t.Errorf("the largest panel left of the popup: %v", got)
	}
	if got := p.Beside(list, work, image.Pt(900, 400), dpi); got != image.Rect(592, 200, 1492, 600) {
		t.Errorf("with room on the left: %v", got)
	}
	if got := p.Beside(list, work, image.Pt(9000, 300), dpi); got != image.Rect(0, 200, 1492, 500) {
		t.Errorf("a wide panel on the left: %v", got)
	}
	// It is the side with more room, whatever the panel shows: the small
	// details and the wide preview that follows are on the same side.
	list = image.Rect(1000, 200, 1960, 878) // 1000 on the left, 600 on the right
	if got := p.Beside(list, work, image.Pt(580, 300), dpi); got != image.Rect(412, 200, 992, 500) {
		t.Errorf("the details beside a popup with more room on the left: %v", got)
	}
	if got := p.Beside(list, work, image.Pt(900, 400), dpi); got != image.Rect(92, 200, 992, 600) {
		t.Errorf("the preview after them: %v", got)
	}
	// A popup in the middle leaves little room on either side, and the panel
	// has that room and no more: it never lies over the popup. With as much
	// room on both sides it is on the right.
	list = image.Rect(800, 200, 1760, 878)
	if got := p.Most(list, work, dpi); got != image.Pt(792, 1400) {
		t.Errorf("the largest panel beside a popup in the middle: %v", got)
	}
	if got := p.Beside(list, work, image.Pt(900, 400), dpi); got != image.Rect(1768, 200, 2560, 600) {
		t.Errorf("beside a popup in the middle: %v", got)
	}
	if got := p.Beside(list, work, image.Pt(9000, 9000), dpi); got != image.Rect(1768, 0, 2560, 1400) {
		t.Errorf("a panel that wants everything there: %v", got)
	}
	list = image.Rect(900, 200, 1860, 878) // 900 on the left, 700 on the right
	if got := p.Most(list, work, dpi); got != image.Pt(892, 1400) {
		t.Errorf("a little more room on the left: %v", got)
	}
	list = image.Rect(850, 200, 1810, 878)
	if got := p.Beside(list, work, image.Pt(900, 400), dpi); got != image.Rect(0, 200, 842, 600) {
		t.Errorf("a preview wider than the room on the left: %v", got)
	}
	// The tightest there is: a popup in the middle of a small screen. The
	// panel is small.
	small := image.Rect(0, 0, 1366, 728)
	list = image.Rect(203, 20, 1163, 698)
	if got := p.Beside(list, small, image.Pt(9000, 9000), dpi); got != image.Rect(1171, 0, 1366, 728) {
		t.Errorf("beside a popup in the middle of a small screen: %v", got)
	}
	// Wherever the popup comes up, on a screen of any size, and whatever the
	// panel wants to show: the two windows share no pixel.
	for _, screen := range []image.Rectangle{work, small, image.Rect(-1920, 0, 0, 1040), image.Rect(0, 0, 2520, 1620)} {
		for _, scaling := range []int{96, 120} {
			size := image.Pt(min(960*scaling/96, screen.Dx()*92/100), min(678*scaling/96, screen.Dy()*86/100))
			for x := screen.Min.X; x <= screen.Max.X-size.X; x += 37 {
				for _, y := range []int{screen.Min.Y, screen.Max.Y - size.Y} {
					list := image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}
					for _, want := range []image.Point{{9000, 9000}, {600, 300}, {40, 40}} {
						got := p.Beside(list, screen, want, scaling)
						if got.Overlaps(list) || !got.In(screen) || got.Empty() {
							t.Fatalf("a popup at %v on %v, a panel that wants %v: it is at %v", list, screen, want, got)
						}
					}
				}
			}
		}
	}
	// A high panel beside a popup that is far down is moved up into the screen.
	list = image.Rect(300, 700, 1260, 1378)
	if got := p.Beside(list, work, image.Pt(900, 1000), dpi); got != image.Rect(1268, 400, 2168, 1400) {
		t.Errorf("a high panel: %v", got)
	}
	// A screen with larger writing: the popup takes most of it, and the
	// panel what is left beside it.
	large := image.Rect(0, 0, 2560, 1528)
	if got := p.Most(image.Rect(0, 100, 1680, 1286), large, 168); got != image.Pt(866, 1528) {
		t.Errorf("at 175 %%, the popup at the left edge: %v", got)
	}
	if got := p.Beside(image.Rect(880, 100, 2560, 1286), large, image.Pt(866, 700), 168); got != image.Rect(0, 100, 866, 800) {
		t.Errorf("at 175 %%, the popup at the right edge: %v", got)
	}
	if got := p.Most(image.Rect(400, 100, 2080, 1286), large, 168); got != image.Pt(466, 1528) {
		t.Errorf("at 175 %%, the popup in the middle: %v", got)
	}

	// Moved by hand, it keeps that place counted from the popup's corner,
	// wherever the popup comes up; its size is still that of its content,
	// and the room beside the popup is not its limit any more.
	list = image.Rect(300, 200, 1260, 878)
	placed := p.Beside(list, work, image.Pt(900, 400), dpi)
	p = p.Left(list, placed, placed.Add(image.Pt(-500, 300)), dpi)
	if !p.Moved || p.Offset != image.Pt(468, 300) || p.Size != (image.Point{}) || p.Most(list, work, dpi) != image.Pt(2252, 1232) {
		t.Fatalf("after a move: %+v, at most %v", p, p.Most(list, work, dpi))
	}
	list = image.Rect(1000, 100, 1960, 778)
	if got := p.Beside(list, work, image.Pt(600, 100), dpi); got != image.Rect(1468, 400, 2068, 500) {
		t.Errorf("at its place beside a popup elsewhere: %v", got)
	}
	// Where that would leave the screen, it is brought inward.
	list = image.Rect(1600, 900, 2560, 1400)
	out := p.Beside(list, work, image.Pt(900, 400), dpi)
	if got := Inward(out, work); out != image.Rect(2068, 1200, 2968, 1600) || got != image.Rect(1660, 1000, 2560, 1400) {
		t.Errorf("at the screen's corner: %v, brought inward %v", out, got)
	}
	// On a screen that is smaller than the window, it is made to fit.
	if got := Inward(image.Rect(100, 100, 1700, 1300), image.Rect(0, 0, 800, 600)); got != image.Rect(0, 0, 800, 600) {
		t.Errorf("on a small screen: %v", got)
	}

	// Made another size by hand, it gets no larger than that from then on.
	list = image.Rect(300, 200, 1260, 878)
	placed = p.Beside(list, work, image.Pt(900, 400), dpi)
	p = p.Left(list, placed, image.Rectangle{Min: placed.Min, Max: placed.Min.Add(image.Pt(700, 500))}, dpi)
	if p.Size != image.Pt(700, 500) || p.Offset != image.Pt(468, 300) || p.Most(list, work, dpi) != image.Pt(700, 500) {
		t.Fatalf("after a resize: %+v", p)
	}
	if got := p.Beside(list, work, image.Pt(9000, 9000), dpi); got.Size() != image.Pt(700, 500) {
		t.Errorf("a large content after the resize: %v", got)
	}
	if got := p.Beside(list, work, image.Pt(600, 100), dpi); got.Size() != image.Pt(600, 100) {
		t.Errorf("a small content after the resize: %v", got)
	}
	// What is remembered holds on a screen with another scaling: there the
	// popup is twice as large in pixels, and so are the way from its corner
	// and the largest size.
	work2 := image.Rect(0, 0, 5120, 2800)
	list = image.Rect(600, 400, 2520, 1756)
	if got := p.Beside(list, work2, image.Pt(9000, 9000), 192); got != image.Rect(1536, 1000, 2936, 2000) {
		t.Errorf("on a screen with twice the scaling: %v", got)
	}
	moved := (Place{}).Left(list, image.Rect(2536, 400, 3536, 900), image.Rect(2636, 500, 3736, 1100), 192)
	if !moved.Moved || moved.Offset != image.Pt(1018, 50) || moved.Size != image.Pt(550, 300) {
		t.Errorf("moved and made another size on that screen: %+v", moved)
	}
	if got := (Place{}).Beside(list, work2, image.Pt(900, 400), 192); got != image.Rect(2536, 400, 3436, 800) {
		t.Errorf("the gap on that screen: %v", got)
	}
	// Found where it was put, nothing changes.
	if got := (Place{}).Left(list, placed, placed, dpi); got != (Place{}) {
		t.Errorf("left where it was put: %+v", got)
	}
	// Made smaller by hand where it stands, it is still beside the popup,
	// and the smaller of its size and the room there.
	list = image.Rect(300, 200, 1260, 878)
	placed = (Place{}).Beside(list, work, image.Pt(900, 400), dpi)
	sized := (Place{}).Left(list, placed, image.Rectangle{Min: placed.Min, Max: placed.Min.Add(image.Pt(700, 1500))}, dpi)
	if sized.Moved || sized.Most(list, work, dpi) != image.Pt(700, 1400) {
		t.Errorf("made another size where it stands: %+v, at most %v", sized, sized.Most(list, work, dpi))
	}
	if got := sized.Beside(list, work, image.Pt(9000, 300), dpi); got != image.Rect(1268, 200, 1968, 500) {
		t.Errorf("its place then: %v", got)
	}
}

func TestStaleListAndHiddenSecrets(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "personal-vault-key-0042-ffee", Title: "Personal vault", Tags: []string{"secret"}})                            // 1
	add(t, s, store.New{Kind: store.File, Content: "C:\\Users\\wjk\\keys\\id_ed25519\nC:\\Users\\wjk\\keys\\id.pub", Tags: []string{"secret"}}) // 2
	add(t, s, store.New{Kind: store.Picture, PNG: []byte("png"), Width: 80, Height: 60, Title: "Personal bank", Tags: []string{"secret"}})      // 3
	m.Open(nil)

	// A query that can't be read: the list stays, and says that it is not
	// this query's.
	m.SetQuery("@!2026-13")
	if !m.Stale() || m.Note == "" || len(m.Entries) != 3 {
		t.Errorf("a date that is none: stale %v, note %q, %d entries", m.Stale(), m.Note, len(m.Entries))
	}
	m.SetQuery("pers")
	if m.Stale() || m.Note != "" || !reflect.DeepEqual(numbers(m), []int64{3, 1}) {
		t.Fatalf("pers: stale %v, note %q, list %v", m.Stale(), m.Note, numbers(m))
	}

	// The picture's line is its window and size, where the search found
	// "pers"; a hidden picture can be viewed like any secret.
	pic := m.Entries[0]
	if line := m.Line(pic); !reflect.DeepEqual(m.MarksIn(pic, line), []Mark{{0, 4}}) || !m.Hidden(pic) {
		t.Errorf("the secret picture's line %q: marks %v, hidden %v", line, m.MarksIn(pic, line), m.Hidden(pic))
	}
	m.Command('V')
	if m.Hidden(pic) || m.Note != "" {
		t.Errorf("Shift+V on a secret picture: hidden %v, note %q", m.Hidden(pic), m.Note)
	}

	// A hidden text is masked, with nothing marked in what shows of it:
	// the search didn't look there. Viewed, it is text like any other. The
	// picture is hidden again: the selection moved on.
	m.Move(1)
	text := m.Entries[1]
	if line := m.Line(text); line != "per********ee" || m.MarksIn(text, line) != nil || m.MarksIn(text, m.Text(text)) != nil || !m.Hidden(pic) {
		t.Errorf("the hidden secret %q is marked: %v; the picture hidden: %v", line, m.MarksIn(text, line), m.Hidden(pic))
	}
	m.Command('V')
	if line := m.Line(text); !reflect.DeepEqual(m.MarksIn(text, line), []Mark{{0, 4}}) {
		t.Errorf("the viewed secret %q: marks %v", line, m.MarksIn(text, line))
	}

	// Secret files: their paths are the secret, also in the details.
	m.SetQuery("#type:file")
	files, _ := m.Current()
	for _, d := range m.Details(files) {
		if strings.Contains(d.Value, "ed25519") || strings.Contains(d.Value, "id.pub") {
			t.Errorf("the details of secret files show %q", d.Value)
		}
	}
	m.Command('V')
	shown := false
	for _, d := range m.Details(files) {
		shown = shown || strings.Contains(d.Value, "id_ed25519")
	}
	if !shown {
		t.Error("the details of viewed secret files don't show their paths")
	}
}

// Nothing tells how large a hidden secret is: no row of the details, and no
// line count behind its type. Shift+V shows both, until the selection moves.
func TestAHiddenSecretHasNoSize(t *testing.T) {
	m, s := open(t)
	key := "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("MIIEvQIBADANBgkq\n", 146) + "-----END PRIVATE KEY-----"
	add(t, s, store.New{Content: "one\ntwo\nthree"})                                                                               // 1: no secret
	add(t, s, store.New{Content: key})                                                                                             // 2: found to be one
	add(t, s, store.New{Content: "line one\nline two\nline three\nline four", Tags: []string{"secret"}})                           // 3: tagged by hand
	add(t, s, store.New{Kind: store.File, Content: "C:\\keys\\a.pem\nC:\\keys\\b.pem\nC:\\keys\\c.pem", Tags: []string{"secret"}}) // 4
	add(t, s, store.New{Content: "Xy7$kq", Secret: true})                                                                          // 5: a short one
	m.Open(nil)                                                                                                                    // 5 4 3 2 1
	size := func(e store.Entry) string {
		for _, d := range m.Details(e) {
			if d.Name == "Size" {
				return d.Value
			}
		}
		return ""
	}
	for i, want := range []struct{ line, kind, shown, size string }{
		{"********", "secret", "secret", "6 characters, 1 line"},
		{"C:\\********em", "file", "file", "3 files"},
		{"lin********ur", "text", "text:4", "38 characters, 4 lines"},
		{"---********--", "secret", "secret:148", fmt.Sprintf("%d characters, 148 lines", len(key))},
	} {
		m.Select(i)
		e, _ := m.Current()
		hidden := func(when string) {
			t.Helper()
			if !m.Hidden(e) || m.Line(e) != want.line || m.Text(e) != want.line || m.Kind(e) != want.kind || size(e) != "" {
				t.Errorf("%s %s: line %q, text %q, type %q, size %q", store.Number(e.ID), when, m.Line(e), m.Text(e), m.Kind(e), size(e))
			}
			for _, d := range m.Details(e) {
				if d.Name != "Tags" && d.Name != "Copied" && d.Name != "Number" && (strings.Contains(d.Value, "148") || strings.Contains(d.Value, "pem\n") || strings.Contains(d.Value, "line one")) {
					t.Errorf("%s %s: the details have %s: %q", store.Number(e.ID), when, d.Name, d.Value)
				}
			}
		}
		hidden("hidden")
		m.Command('V')
		if m.Hidden(e) || m.Text(e) != e.Content || m.Kind(e) != want.shown || size(e) != want.size {
			t.Errorf("%s shown: type %q, size %q", store.Number(e.ID), m.Kind(e), size(e))
		}
		m.Command('V')
		hidden("hidden again")
		m.Command('V')
		m.Move(1)
		m.Move(-1)
		hidden("after the selection moved")
	}
	// What is no secret has its size all along.
	m.Select(4)
	if e, _ := m.Current(); m.Kind(e) != "text:3" || size(e) != "13 characters, 3 lines" {
		t.Errorf("a text that is no secret: type %q, size %q", m.Kind(e), size(e))
	}
}

func TestWhatIsWrittenInAPicture(t *testing.T) {
	m, s := open(t)
	shot := func(name string) store.Entry {
		return add(t, s, store.New{Kind: store.Picture, PNG: []byte(name), Width: 800, Height: 600, Title: name})
	}
	unread, blank, invoice, login := shot("unread"), shot("blank"), shot("invoice"), shot("login")
	for id, text := range map[int64]string{blank.ID: "", invoice.ID: "Rechnung für Jörg\nBetrag: 148,00 €", login.ID: "Login\npassword: " + "Sommer2026!x"} {
		if _, err := s.SetText(id, text); err != nil {
			t.Fatal(err)
		}
	}
	text := func(e store.Entry) (lines []string) {
		for _, d := range m.Details(e) {
			if d.Name == "Text" || d.Written || d.Name == "" {
				lines = append(lines, fmt.Sprintf("%s|%s|%v", d.Name, d.Value, d.Written))
			}
		}
		return lines
	}
	m.Open(nil)
	byID := map[int64]store.Entry{}
	for _, e := range m.Entries {
		byID[e.ID] = e
	}

	// A word that is written in a picture finds it, and is marked there.
	m.SetQuery("betrag")
	if got := numbers(m); !reflect.DeepEqual(got, []int64{invoice.ID}) {
		t.Fatalf("found %v", got)
	}
	e, _ := m.Current()
	if m.Written(e) != "Rechnung für Jörg\nBetrag: 148,00 €" {
		t.Errorf("written: %q", m.Written(e))
	}
	if got := m.WrittenMarks(e, "Betrag: 148,00 €"); !reflect.DeepEqual(got, []Mark{{0, 6}}) {
		t.Errorf("marks: %v", got)
	}
	if got := text(e); !reflect.DeepEqual(got, []string{"Text|Rechnung für Jörg|true", "|Betrag: 148,00 €|true"}) {
		t.Errorf("details: %q", got)
	}

	// The details say when there is no text, and when nobody has looked yet.
	if got := text(byID[blank.ID]); !reflect.DeepEqual(got, []string{"Text|(none)|false"}) || m.Written(byID[blank.ID]) != "" {
		t.Errorf("a picture without text: %q", got)
	}
	if got := text(byID[unread.ID]); !reflect.DeepEqual(got, []string{"Text|(not read yet)|false"}) || m.Written(byID[unread.ID]) != "" {
		t.Errorf("an unread picture: %q", got)
	}

	// A secret picture's text is masked, on one line and without marks,
	// until V shows it.
	m.SetQuery("0x" + store.Number(login.ID))
	e, _ = m.Current()
	if !e.Secret() || m.Written(e) != "Log********!x" || m.WrittenMarks(e, "Log********!x") != nil {
		t.Fatalf("a secret picture's text: %q", m.Written(e))
	}
	if got := text(e); !reflect.DeepEqual(got, []string{"Text|Log********!x|false"}) {
		t.Errorf("its details: %q", got)
	}
	m.Command('V')
	if got := text(e); m.Written(e) != e.Text || !reflect.DeepEqual(got, []string{"Text|Login|true", "|password: " + "Sommer2026!x" + "|true"}) {
		t.Errorf("revealed: %q, %q", m.Written(e), got)
	}

	// A picture read while the popup is up takes its place in the list.
	m.SetQuery("")
	read, err := s.SetText(unread.ID, "now it is read")
	if err != nil {
		t.Fatal(err)
	}
	m.Replace(read)
	if got := m.Entries[len(m.Entries)-1]; got.ID != unread.ID || m.Written(got) != "now it is read" {
		t.Errorf("replaced: %+v", got)
	}
}

func TestFormatInTheTagLine(t *testing.T) {
	_, s := open(t)
	e := add(t, s, store.New{Content: `{"name": "nclip"}`, App: "code", Tags: []string{"zeta", "alpha"}})
	if got := TagLine(e); got != "#alpha #zeta #format:json #app:code" {
		t.Errorf("tag line: %q", got)
	}
}

// What was asked for at one spot and takes a while, as reading a picture to
// paste its text does, is meant for that spot. Anything that makes the popup
// search, select or show something else makes it another spot.
func TestSpot(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "a note"})
	shot := add(t, s, store.New{Kind: store.Picture, PNG: []byte("png"), Width: 8, Height: 8, Title: "Shot"})
	m.Open([]string{"wojtek-work", "wojtek-private"})
	at := m.Spot()
	if e, _ := m.Current(); e.ID != shot.ID {
		t.Fatal("the picture is not selected")
	}
	// What does not move the popup leaves the spot: a note in the last row,
	// the other view, and the selected picture's text arriving.
	m.Note = "Reading the picture's text …"
	m.ToggleView()
	read, _ := s.SetText(shot.ID, "now it is read")
	m.Replace(read)
	if m.Spot() != at {
		t.Error("the spot changed though the popup did not move")
	}
	for name, move := range map[string]func(){
		"another entry selected": func() { m.Move(1) },
		// The same picture is still the first of what is listed.
		"a search that still finds it": func() { m.SetQuery("shot") },
		// The list keeps what the last search found, with the picture selected.
		"a search that can't be read": func() { m.SetQuery("@!2026-1") },
		"the details":                 func() { m.Command('D') },
		"the preview":                 func() { m.Command('P') },
		"the tag line":                func() { m.Command('T') },
		"another persona":             func() { m.CyclePersona() },
	} {
		m.Open(m.Personas)
		m.Persona = ""
		m.Open(m.Personas)
		if m.Spot() != at {
			t.Fatalf("%s: the popup opens at another spot", name)
		}
		move()
		if e, _ := m.Current(); m.Spot() == at {
			t.Errorf("%s: still the same spot, with %s selected", name, store.Number(e.ID))
		}
	}
}

// The preview and the details show one entry. When the list has none left,
// as after Shift+Tab to a persona that copied nothing, the popup is back on
// the list, which says that nothing was found.
func TestNoEntryLeftToShow(t *testing.T) {
	for _, letter := range "PD" {
		m, s := open(t)
		add(t, s, store.New{Content: "a note"})
		m.Open([]string{"wojtek-work", "wojtek-private"})
		m.Command(letter)
		if m.Mode == List {
			t.Fatalf("%c did not leave the list", letter)
		}
		m.CyclePersona() // wojtek-work, who copied the note
		if m.Mode == List || len(m.Entries) != 1 {
			t.Fatalf("%c with an entry to show: mode %v, %d entries", letter, m.Mode, len(m.Entries))
		}
		m.CyclePersona() // wojtek-private, who copied nothing
		if m.Mode != List || len(m.Entries) != 0 {
			t.Errorf("%c with nothing to show: mode %v, %d entries", letter, m.Mode, len(m.Entries))
		}
	}
}

func TestArrowsAndThePanel(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "one"})
	add(t, s, store.New{Content: "two"})
	m.Open(nil)
	// ← opens the details and → closes them; → opens the preview and ←
	// closes it. So two steps lead from one to the other, over the list.
	steps := func(keys string) (modes []Mode) {
		for _, k := range keys {
			if k == '←' {
				m.Left()
			} else {
				m.Right()
			}
			modes = append(modes, m.Mode)
		}
		return modes
	}
	if got := steps("←→→←←→"); !reflect.DeepEqual(got, []Mode{Details, List, Preview, List, Details, List}) {
		t.Errorf("the arrows lead through %v", got)
	}
	if steps("←←")[1] != Details || m.Panel() != true {
		t.Error("← in the details should stay there")
	}
	if steps("→→→")[2] != Preview {
		t.Error("→ in the preview should stay there")
	}
	// The arrows up and down flip through the entries in both, and the
	// letters still switch.
	m.Move(1)
	if e, _ := m.Current(); e.ID != 1 || m.Mode != Preview {
		t.Errorf("flipping in the preview: entry %d, mode %d", e.ID, m.Mode)
	}
	m.Command('D')
	if m.Mode != Details {
		t.Error("Shift+D from the preview")
	}
	// The search goes on while the panel is up, and the panel shows what
	// is found; with nothing found there is nothing to show.
	m.SetQuery("two")
	if e, _ := m.Current(); e.ID != 2 || m.Mode != Details || !m.Panel() {
		t.Errorf("searching beside the details: entry %d, mode %d", e.ID, m.Mode)
	}
	m.SetQuery("three")
	if m.Mode != List || m.Panel() {
		t.Errorf("nothing found: mode %d", m.Mode)
	}
	m.Left()
	if m.Mode != List {
		t.Error("the details of nothing")
	}
	// Under the tag line the panel stays.
	m.SetQuery("")
	m.Right()
	m.Command('T')
	if m.Mode != Tagging || !m.Panel() || m.Behind() != Preview {
		t.Errorf("the tag line over the preview: mode %d, behind %d", m.Mode, m.Behind())
	}
}

func TestMarkedEntries(t *testing.T) {
	m, s := open(t)
	for _, c := range []string{"one", "two", "three", "four"} {
		add(t, s, store.New{Content: c, Tags: []string{"all", c}})
	}
	m.Open(nil) // 4 3 2 1
	if got := m.Chosen(); !reflect.DeepEqual(got, []int64{4}) {
		t.Errorf("without marks the selected entry is chosen: %v", got)
	}
	// A mark goes on to the next entry; a second one on the same takes it
	// off. The order is the order of marking.
	m.Move(2)
	m.ToggleMark() // 2
	m.Move(-3)
	m.ToggleMark() // 4
	m.ToggleMark() // 3
	if got := m.Chosen(); !reflect.DeepEqual(got, []int64{2, 4, 3}) || m.Selected != 2 || m.MarkedCount() != 3 {
		t.Fatalf("marked %v, selection at %d", got, m.Selected)
	}
	if m.Marked(2) != 1 || m.Marked(4) != 2 || m.Marked(1) != 0 {
		t.Errorf("the order of the marks: %d %d %d", m.Marked(2), m.Marked(4), m.Marked(1))
	}
	m.Move(-1)
	m.ToggleMark()
	if got := m.Chosen(); !reflect.DeepEqual(got, []int64{2, 4}) {
		t.Errorf("after one mark came off: %v", got)
	}
	// Marks hold while the search changes.
	m.SetQuery("one")
	m.ToggleMark()
	m.SetQuery("")
	if got := m.Chosen(); !reflect.DeepEqual(got, []int64{2, 4, 1}) {
		t.Errorf("marked across searches: %v", got)
	}

	// The tag line is for all of them: it shows the tags any of them has,
	// and only what is changed in it is changed, on each.
	m.Command('T')
	if m.Mode != Tagging || m.Tag != "#all #four #one #two " || !reflect.DeepEqual(m.Tagged(), []int64{2, 4, 1}) {
		t.Fatalf("the tag line of three entries: %q for %v", m.Tag, m.Tagged())
	}
	m.SetTag("#all #four #two #new")
	m.ApplyTag()
	if m.Mode != List || m.Note != "" {
		t.Fatalf("after saving: mode %d, note %q", m.Mode, m.Note)
	}
	for id, want := range map[int64][]string{
		1: {"all", "new", "type:text"},         // #one came off, #new on
		2: {"all", "new", "two", "type:text"},  // keeps #two, which stayed in the line
		4: {"all", "four", "new", "type:text"}, // and does not get #two
		3: {"all", "three", "type:text"},       // not marked
	} {
		if e, _ := s.Get(id); !reflect.DeepEqual(e.Tags, want) {
			t.Errorf("entry %d has %v, want %v", id, e.Tags, want)
		}
	}
	if m.MarkedCount() != 3 {
		t.Error("tagging took the marks off")
	}
	// A new use of the popup starts without marks.
	m.Open(nil)
	if m.MarkedCount() != 0 {
		t.Error("marks from the last use")
	}
}

// What could not be done to an entry leaves it in the list. Only what was
// really moved, restored or deleted drops out, and what is gone already.
func TestAFailedActionLeavesTheEntry(t *testing.T) {
	m, s := open(t)
	for _, c := range []string{"one", "two", "three", "four"} {
		add(t, s, store.New{Content: c})
	}
	m.Open(nil) // 4 3 2 1
	m.act([]int64{4, 3, 2}, func(id int64) error {
		switch id {
		case 4:
			return nil
		case 3:
			return store.ErrNotFound
		}
		return errors.New("the disk is full")
	}, "moved to the trash")
	if !reflect.DeepEqual(numbers(m), []int64{2, 1}) || m.Note != "the disk is full" || m.Done != "" {
		t.Errorf("one done, one gone, one failed: %v, note %q, done %q", numbers(m), m.Note, m.Done)
	}
	// With the keys: a history that can't be written to.
	s.Close()
	m.Delete()
	if !reflect.DeepEqual(numbers(m), []int64{2, 1}) || m.Note == "" || m.Done != "" {
		t.Errorf("Del that failed: %v, note %q, done %q", numbers(m), m.Note, m.Done)
	}
	m.ToggleMark()
	m.ToggleMark()
	m.Delete()
	if !reflect.DeepEqual(numbers(m), []int64{2, 1}) || m.Note == "" {
		t.Errorf("Del on two marked that failed: %v, note %q", numbers(m), m.Note)
	}
	m.trash = true // as /trash has it
	m.Command('R')
	m.Delete()
	if !reflect.DeepEqual(numbers(m), []int64{2, 1}) || m.Note == "" || m.Done != "" {
		t.Errorf("a restore and a deleting for good that failed: %v, note %q, done %q", numbers(m), m.Note, m.Done)
	}
}

func TestTrashInThePopup(t *testing.T) {
	m, s := open(t)
	for _, c := range []string{"one", "two", "three", "four", "five"} {
		add(t, s, store.New{Content: c})
	}
	m.Open(nil) // 5 4 3 2 1
	// Del moves the selected entry to the trash, without asking; the
	// selection stays at its place.
	m.Move(1)
	m.Delete()
	if !reflect.DeepEqual(numbers(m), []int64{5, 3, 2, 1}) || m.Selected != 1 || !strings.Contains(m.Done, "00004") || m.Note != "" {
		t.Fatalf("after Del: %v, at %d, %q %q", numbers(m), m.Selected, m.Done, m.Note)
	}
	if e, _ := s.Get(4); !e.Trashed {
		t.Error("the entry is not in the trash")
	}
	// With marks, all of them go.
	m.ToggleMark() // 3
	m.Move(1)
	m.ToggleMark() // 1
	m.Delete()
	if !reflect.DeepEqual(numbers(m), []int64{5, 2}) || m.MarkedCount() != 0 || !strings.Contains(m.Done, "2 entries") {
		t.Fatalf("after Del on two marked: %v, %q", numbers(m), m.Done)
	}
	// No search finds them, and the tag is nobody's to see.
	m.SetQuery("three")
	if len(m.Entries) != 0 {
		t.Errorf("a search finds what is in the trash: %v", numbers(m))
	}
	m.SetQuery("#trash")
	if len(m.Entries) != 0 {
		t.Errorf("#trash finds %v", numbers(m))
	}

	// /trash shows the trash, alone or with a search in it. While it is
	// being typed it is no word to search for: /t is the texts, as anywhere,
	// and what follows it leaves the history as it is.
	for typed, want := range map[string][]int64{"/": {5, 2}, "/t": {5, 2}, "/tr": {5, 2}, "/tras": {5, 2}, "/trash": {4, 3, 1}} {
		m.SetQuery(typed)
		if m.Trash() != (typed == "/trash") || !reflect.DeepEqual(numbers(m), want) || m.Note != "" {
			t.Fatalf("%s: trash %v, %v, %q", typed, m.Trash(), numbers(m), m.Note)
		}
	}
	m.SetQuery("/trash thr")
	if !reflect.DeepEqual(numbers(m), []int64{3}) {
		t.Errorf("a search in the trash: %v", numbers(m))
	}
	e, _ := m.Current()
	for _, d := range m.Details(e) {
		if strings.Contains(d.Value, "trash") {
			t.Errorf("the details show %q", d.Value)
		}
	}
	m.Command('T')
	if m.Tag != "" {
		t.Errorf("the tag line in the trash opened with %q", m.Tag)
	}
	m.SetTag("trash")
	m.ApplyTag()
	if m.Mode != Tagging || m.Note == "" {
		t.Errorf("#trash was given by its name: mode %d, note %q", m.Mode, m.Note)
	}
	m.Escape()
	// Shift+R brings it back.
	m.Command('R')
	if len(m.Entries) != 0 || !strings.Contains(m.Done, "restored") {
		t.Errorf("after Shift+R: %v, %q", numbers(m), m.Done)
	}
	if e, _ := s.Get(3); e.Trashed {
		t.Error("the entry is still in the trash")
	}
	// Del there deletes for good, the marked ones together.
	m.SetQuery("/trash")
	m.ToggleMark()
	m.ToggleMark()
	m.Delete()
	if len(m.Entries) != 0 || !strings.Contains(m.Done, "for good") {
		t.Errorf("after Del in the trash: %v, %q", numbers(m), m.Done)
	}
	for _, id := range []int64{4, 1} {
		if _, err := s.Get(id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("entry %d after Del in the trash: %v", id, err)
		}
	}
	// What is marked in the history is not marked in the trash, where Del
	// deletes for good.
	m.SetQuery("")
	m.ToggleMark()
	m.SetQuery("/trash")
	if m.MarkedCount() != 0 {
		t.Error("marks were taken into the trash")
	}
	m.SetQuery("")
	if !reflect.DeepEqual(numbers(m), []int64{5, 3, 2}) || m.Trash() {
		t.Errorf("back in the history: %v", numbers(m))
	}
	// An entry that went meanwhile is passed over.
	s.Delete(5)
	m.Delete()
	if m.Note == "" || !reflect.DeepEqual(numbers(m), []int64{3, 2}) {
		t.Errorf("Del on an entry that is gone: %q, %v", m.Note, numbers(m))
	}
}

func TestPinsInThePopup(t *testing.T) {
	m, s := open(t)
	for i := 1; i <= 6; i++ {
		tags := []string{}
		if i%2 == 0 {
			tags = append(tags, "even")
		}
		add(t, s, store.New{Content: fmt.Sprintf("entry %d", i), Tags: tags})
	}
	pin := func(id int64) {
		t.Helper()
		if _, err := s.Tag(id, []string{"pin"}); err != nil {
			t.Fatal(err)
		}
	}
	pin(2)
	pin(5)
	m.Open(nil)
	// The pinned on top, the most recently pinned first, then the rest.
	if !reflect.DeepEqual(numbers(m), []int64{5, 2, 6, 4, 3, 1}) || m.Pins() != 2 {
		t.Fatalf("the list: %v, %d pins", numbers(m), m.Pins())
	}
	// In a search the pinned matches come first.
	m.SetQuery("#even")
	if !reflect.DeepEqual(numbers(m), []int64{2, 6, 4}) || m.Pins() != 1 {
		t.Errorf("#even: %v, %d pins", numbers(m), m.Pins())
	}
	// Pinning from the tag line moves the entry up at once, and the
	// selection stays on it; taking the tag off unpins.
	m.SetQuery("")
	m.Move(4) // entry 3
	m.Command('T')
	m.SetTag("#pin")
	m.ApplyTag()
	if e, _ := m.Current(); !reflect.DeepEqual(numbers(m), []int64{3, 5, 2, 6, 4, 1}) || e.ID != 3 || m.Pins() != 3 {
		t.Fatalf("after pinning 3: %v, selected %d", numbers(m), e.ID)
	}
	m.Move(1) // entry 5
	m.Command('T')
	if m.Tag != "#pin " {
		t.Fatalf("the tag line of a pinned entry: %q", m.Tag)
	}
	m.SetTag("")
	m.ApplyTag()
	if e, _ := m.Current(); !reflect.DeepEqual(numbers(m), []int64{3, 2, 6, 5, 4, 1}) || e.ID != 5 || m.Pins() != 2 {
		t.Errorf("after unpinning 5: %v, selected %d", numbers(m), e.ID)
	}
	// A pinned entry that goes to the trash is no pin there: the trash is
	// in the order of the history.
	m.Move(-3)
	m.Delete() // entry 3
	if !reflect.DeepEqual(numbers(m), []int64{2, 6, 5, 4, 1}) || m.Pins() != 1 {
		t.Errorf("after the pinned 3 went to the trash: %v, %d pins", numbers(m), m.Pins())
	}
	m.Move(3)
	m.Delete() // entry 4
	m.SetQuery("/trash")
	if !reflect.DeepEqual(numbers(m), []int64{4, 3}) || m.Pins() != 0 {
		t.Errorf("the trash: %v, %d pins", numbers(m), m.Pins())
	}
}

func TestPinsAndALongHistory(t *testing.T) {
	m, s := open(t)
	for i := 1; i <= 450; i++ {
		add(t, s, store.New{Content: fmt.Sprintf("entry %d", i)})
	}
	for _, id := range []int64{7, 300} {
		if _, err := s.Tag(id, []string{"pin"}); err != nil {
			t.Fatal(err)
		}
	}
	m.Open(nil)
	if len(m.Entries) != 202 || m.Entries[0].ID != 300 || m.Entries[1].ID != 7 || m.Entries[2].ID != 450 || !m.More() {
		t.Fatalf("the first page: %d entries, %d %d %d", len(m.Entries), m.Entries[0].ID, m.Entries[1].ID, m.Entries[2].ID)
	}
	// Reading on, every entry comes once, the pinned ones not a second time.
	m.Move(1000)
	m.Move(1000)
	m.Move(1000)
	seen := map[int64]int{}
	for _, e := range m.Entries {
		seen[e.ID]++
	}
	if len(m.Entries) != 450 || len(seen) != 450 || m.More() {
		t.Errorf("read to the end: %d entries, %d different", len(m.Entries), len(seen))
	}
}

func TestHelp(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "invoice one"})
	add(t, s, store.New{Content: "something else"})
	m.Open(nil)
	// /? brings up the help and is not kept; the search is as it was.
	m.SetQuery("/")
	if m.Mode != List || m.Note != "" || len(m.Entries) != 2 {
		t.Fatalf("after /: mode %d, note %q, %v", m.Mode, m.Note, numbers(m))
	}
	m.SetQuery("/?")
	if m.Mode != Help || m.Query != "" || len(m.Entries) != 2 {
		t.Fatalf("after /?: mode %d, query %q", m.Mode, m.Query)
	}
	if m.Escape() || m.Mode != List {
		t.Error("Esc from the help should go back to the list")
	}
	m.SetQuery("invoice /?")
	if m.Mode != Help || m.Query != "invoice" || !reflect.DeepEqual(numbers(m), []int64{1}) {
		t.Errorf("/? behind a search: mode %d, query %q, %v", m.Mode, m.Query, numbers(m))
	}
	m.Escape()
	// A word that only has it in it is a word.
	m.SetQuery("what/?")
	if m.Mode != List {
		t.Error("a word with /? in it brought up the help")
	}
	// The help says what the task asks of it.
	all := ""
	for _, l := range append(append([][2]string{}, HelpKeys...), HelpSearch...) {
		all += l[0] + " " + l[1] + "\n"
	}
	for _, want := range []string{"Enter", "Ctrl+Enter", "←", "→", "Space", "Insert", "Shift+T", "#pin", "Del", "Shift+R", "Shift+V", "Shift+S", "#bank", "@wojtek", "@!today", "0x3f", `\#`, "/p", "/trash", "/?", "#keep", "#mem-"} {
		if want == "Insert" && runtime.GOOS == "darwin" {
			continue // a Mac's keyboard has none
		}
		if !strings.Contains(all, want) {
			t.Errorf("the help does not mention %s", want)
		}
	}
}

// setup is a computer for the settings page: a config file in a folder, an
// autostart switch, and what was opened.
type setup struct {
	dir    string
	auto   bool
	opened []string
	hotkey error // what saving another hotkey fails with
	saving error // what every saving fails with
}

func newSetup(t *testing.T, m *Model) *setup {
	c := &setup{dir: t.TempDir()}
	os.WriteFile(app.ConfigFile(c.dir), []byte(`{"personas": ["wojtek-work", "wojtek-private"], "active": "wojtek-work", "later": "kept"}`), 0o600)
	m.Setup = &Setup{
		Config: func() app.Config { return app.LoadConfig(c.dir) },
		Save: func(cfg app.Config) error {
			if c.saving != nil {
				return c.saving
			}
			if cfg.Hotkey != app.LoadConfig(c.dir).Hotkey && c.hotkey != nil {
				return c.hotkey
			}
			return app.SaveConfig(c.dir, cfg)
		},
		Autostart:    func() bool { return c.auto },
		SetAutostart: func(on bool) error { c.auto = on; return nil },
		Words:        func() ([]string, error) { return strings.Fields(strings.Repeat("abandon ", 23) + "art"), nil },
		Show:         func(path string) error { c.opened = append(c.opened, path); return nil },
		Pictures:     filepath.Join(c.dir, "images"),
		File:         app.ConfigFile(c.dir),
	}
	return c
}

// The Theme row goes system, light, dark and round again, and config.json
// keeps it; system is no key at all, as out of the box.
func TestTheThemeSetting(t *testing.T) {
	m, _ := open(t)
	c := newSetup(t, m)
	m.Open(nil)
	m.Command('S')
	for m.Set.Row().Is != SetTheme {
		m.SettingsMove(1)
	}
	for _, want := range []struct{ value, theme string }{{"light", app.ThemeLight}, {"dark", app.ThemeDark}, {"system", ""}, {"light", app.ThemeLight}} {
		m.SettingsEnter()
		if r := m.Set.Row(); r.Is != SetTheme || !strings.HasPrefix(r.Value, want.value) || app.LoadConfig(c.dir).Theme != want.theme {
			t.Fatalf("after Enter: %+v, config %q, want %q", r, app.LoadConfig(c.dir).Theme, want.theme)
		}
	}
	for theme, dark := range map[string][2]bool{"": {false, true}, app.ThemeLight: {false, false}, app.ThemeDark: {true, true}} {
		if got := (app.Config{Theme: theme}); got.Dark(false) != dark[0] || got.Dark(true) != dark[1] {
			t.Errorf("theme %q: dark %v %v, want %v", theme, got.Dark(false), got.Dark(true), dark)
		}
	}
}

func TestSettings(t *testing.T) {
	m, s := open(t)
	add(t, s, store.New{Content: "at work", Copier: "wojtek-work"})
	add(t, s, store.New{Content: "at home", Copier: "wojtek-private"})
	// Without anything to set there is no page.
	m.Open(nil)
	m.Command('S')
	if m.Mode != List || m.Note == "" {
		t.Errorf("settings without a setup: mode %d, note %q", m.Mode, m.Note)
	}
	c := newSetup(t, m)
	cfg := func() app.Config { return app.LoadConfig(c.dir) }
	m.Open(cfg().Personas)
	m.Command('S')
	if m.Mode != Settings {
		t.Fatal("Shift+S didn't open the settings")
	}
	row := func(is Setting) Row {
		t.Helper()
		for i, r := range m.Set.Rows {
			if r.Is == is {
				m.Set.Selected = i
				return r
			}
		}
		t.Fatalf("no row %d", is)
		return Row{}
	}
	names := func() (out []string) {
		for _, r := range m.Set.Rows {
			if r.Is == SetPersona {
				out = append(out, r.Name+"|"+r.Value)
			}
		}
		return out
	}
	if got := names(); len(got) != 2 || got[0] != "@wojtek-work|default: new copies are this persona's" || got[1] != "@wojtek-private|" {
		t.Fatalf("the personas: %q", got)
	}

	// Enter on a persona makes it the default.
	m.SettingsMove(1)
	m.SettingsEnter()
	if cfg().Active != "wojtek-private" || m.Active != "wojtek-private" || !strings.HasPrefix(names()[1], "@wojtek-private|default") {
		t.Errorf("after Enter on the second persona: config %q, model %q, %q", cfg().Active, m.Active, names())
	}
	// A new one: Enter on its row opens the line, Enter saves the name.
	row(SetNewPersona)
	m.SettingsEnter()
	if !m.Set.Editing || m.Set.Edit != "" {
		t.Fatalf("the line for a new persona: %+v", m.Set)
	}
	m.SetEdit("two words")
	m.SettingsEnter()
	if !m.Set.Editing || m.Note == "" {
		t.Errorf("a name of two words: editing %v, note %q", m.Set.Editing, m.Note)
	}
	m.SetEdit("Wojtek-Work")
	m.SettingsEnter()
	if !m.Set.Editing || !strings.Contains(m.Note, "already") {
		t.Errorf("a name that is taken: editing %v, note %q", m.Set.Editing, m.Note)
	}
	m.SetEdit("@Wojtek-Club")
	m.SettingsEnter()
	if m.Set.Editing || m.Note != "" || !reflect.DeepEqual(cfg().Personas, []string{"wojtek-work", "wojtek-private", "wojtek-club"}) || m.Set.Row().Persona != "wojtek-club" {
		t.Fatalf("after a new persona: %v, note %q, selected %+v", cfg().Personas, m.Note, m.Set.Row())
	}
	if !reflect.DeepEqual(m.Personas, cfg().Personas) {
		t.Errorf("the popup's personas: %v", m.Personas)
	}
	// Esc in the line cancels, and leaves the page up.
	m.SettingsCommand('R')
	m.SetEdit("something")
	if m.Escape() || m.Mode != Settings || m.Set.Editing || len(cfg().Personas) != 3 {
		t.Errorf("Esc in the line: mode %d, editing %v", m.Mode, m.Set.Editing)
	}
	// Its place in the order Shift+Tab goes through: up twice, down once.
	m.SettingsOrder(-1)
	m.SettingsOrder(-1)
	m.SettingsOrder(-1) // at the top already
	m.SettingsOrder(1)
	if !reflect.DeepEqual(cfg().Personas, []string{"wojtek-work", "wojtek-club", "wojtek-private"}) || m.Set.Row().Persona != "wojtek-club" {
		t.Errorf("after reordering: %v, selected %q", cfg().Personas, m.Set.Row().Persona)
	}
	// Renamed, its copies go along: they are that persona's.
	m.Set.Selected = 0
	m.SettingsCommand('R')
	if !m.Set.Editing || m.Set.Edit != "wojtek-work" {
		t.Fatalf("the line for another name: %+v", m.Set)
	}
	m.SetEdit("wojtek-office")
	m.SettingsEnter()
	if !reflect.DeepEqual(cfg().Personas, []string{"wojtek-office", "wojtek-club", "wojtek-private"}) || m.Note != "" {
		t.Fatalf("after renaming: %v, %q", cfg().Personas, m.Note)
	}
	if e, _ := s.Get(1); e.Copier != "wojtek-office" {
		t.Errorf("the renamed persona's copy is @%s's", e.Copier)
	}
	// A name that can't be saved renames nothing in the history either:
	// the file and the copies stay together.
	c.saving = errors.New("config.json can't be written")
	m.SettingsCommand('R')
	m.SetEdit("wojtek-desk")
	m.SettingsEnter()
	if e, _ := s.Get(1); e.Copier != "wojtek-office" || cfg().Personas[0] != "wojtek-office" || m.Note != "config.json can't be written" || !m.Set.Editing {
		t.Errorf("a rename that could not be saved: copy @%s, config %v, note %q, editing %v", e.Copier, cfg().Personas, m.Note, m.Set.Editing)
	}
	c.saving = nil
	m.Escape()
	// Removed, it is out of the switch, and its copies keep its name. The
	// default goes on to the first that is left.
	row(SetPersona)
	m.Set.Selected = 2 // wojtek-private, the default
	m.SettingsDelete()
	if !reflect.DeepEqual(cfg().Personas, []string{"wojtek-office", "wojtek-club"}) || cfg().Active != "wojtek-office" {
		t.Errorf("after removing the default: %v, default %q", cfg().Personas, cfg().Active)
	}
	if e, _ := s.Get(2); e.Copier != "wojtek-private" {
		t.Errorf("the removed persona's copy is @%s's", e.Copier)
	}
	m.Set.Selected = 0
	m.SettingsDelete()
	m.SettingsDelete()
	if len(cfg().Personas) != 1 || m.Note == "" {
		t.Errorf("the last persona: %v, note %q", cfg().Personas, m.Note)
	}

	// The hotkey: what the watcher refuses stays as it was, and says why.
	if r := row(SetHotkey); r.Value != "Ctrl+`" {
		t.Errorf("the hotkey's row: %+v", r)
	}
	m.SettingsEnter()
	c.hotkey = errors.New("that is not a hotkey")
	m.SetEdit("V")
	m.SettingsEnter()
	if !m.Set.Editing || m.Note != "that is not a hotkey" || cfg().Hotkey != "Ctrl+`" {
		t.Errorf("a hotkey that is none: editing %v, note %q, config %q", m.Set.Editing, m.Note, cfg().Hotkey)
	}
	c.hotkey = nil
	m.SetEdit(" Ctrl+Alt+V ")
	m.SettingsEnter()
	if m.Set.Editing || cfg().Hotkey != "Ctrl+Alt+V" || row(SetHotkey).Value != "Ctrl+Alt+V" {
		t.Errorf("another hotkey: editing %v, config %q", m.Set.Editing, cfg().Hotkey)
	}
	// One that turned out to be taken is set back from outside.
	back := cfg()
	back.Hotkey = "Ctrl+`"
	app.SaveConfig(c.dir, back)
	m.SettingsChanged("Ctrl+Alt+V is not free.")
	if row(SetHotkey).Value != "Ctrl+`" || m.Note != "Ctrl+Alt+V is not free." {
		t.Errorf("a hotkey taken back: %+v, %q", row(SetHotkey), m.Note)
	}

	// Start with Windows is a switch.
	if r := row(SetAutostart); r.Value != "off" {
		t.Errorf("autostart: %+v", r)
	}
	m.SettingsEnter()
	if !c.auto || row(SetAutostart).Value != "on" {
		t.Errorf("autostart after Enter: %v, %+v", c.auto, row(SetAutostart))
	}
	// Apps to ignore, as people write them.
	row(SetIgnore)
	m.SettingsEnter()
	m.SetEdit("KeePassXC.exe, #app:1password  keepassxc")
	m.SettingsEnter()
	if !reflect.DeepEqual(cfg().Ignore, []string{"keepassxc", "1password"}) || row(SetIgnore).Value != "keepassxc, 1password" {
		t.Errorf("apps to ignore: %v, %+v", cfg().Ignore, row(SetIgnore))
	}
	m.SettingsEnter()
	m.SetEdit("")
	m.SettingsEnter()
	if len(cfg().Ignore) != 0 || row(SetIgnore).Value != "none" {
		t.Errorf("no apps to ignore: %v", cfg().Ignore)
	}
	// How long the history is kept: forever, or days.
	if r := row(SetKeep); r.Value != "forever" {
		t.Errorf("keeping: %+v", r)
	}
	m.SettingsEnter()
	m.SetEdit("soon")
	m.SettingsEnter()
	if !m.Set.Editing || m.Note == "" || cfg().KeepDays != 0 {
		t.Errorf("days that are none: editing %v, note %q", m.Set.Editing, m.Note)
	}
	m.SetEdit("90 days")
	m.SettingsEnter()
	if cfg().KeepDays != 90 || row(SetKeep).Value != "90 days" {
		t.Errorf("ninety days: %d, %+v", cfg().KeepDays, row(SetKeep))
	}
	m.SettingsEnter()
	if m.Set.Edit != "90" {
		t.Errorf("the line opens with %q", m.Set.Edit)
	}
	m.SetEdit("")
	m.SettingsEnter()
	if cfg().KeepDays != 0 {
		t.Errorf("forever again: %d", cfg().KeepDays)
	}
	// The recovery words show on Enter, and Esc puts them away before it
	// leaves the page.
	row(SetWords)
	m.SettingsEnter()
	if len(m.Set.Words) != 24 || row(SetWords).Value != "Hide" {
		t.Fatalf("the recovery words: %v", m.Set.Words)
	}
	if m.Escape() || m.Mode != Settings || m.Set.Words != nil || row(SetWords).Value != "Show" {
		t.Errorf("Esc with the words shown: mode %d, words %v, the row says %q", m.Mode, m.Set.Words, row(SetWords).Value)
	}
	m.SettingsEnter()
	m.SettingsEnter()
	if m.Set.Words != nil {
		t.Error("a second Enter should put the words away")
	}
	// The pictures' folder and the config file open.
	row(SetPictures)
	m.SettingsEnter()
	row(SetFile)
	m.SettingsEnter()
	if !reflect.DeepEqual(c.opened, []string{filepath.Join(c.dir, "images"), app.ConfigFile(c.dir)}) {
		t.Errorf("opened: %v", c.opened)
	}
	// What else was in the file is still there, and it reads as a person
	// would write it.
	raw, _ := os.ReadFile(app.ConfigFile(c.dir))
	if !strings.Contains(string(raw), `"later": "kept"`) || !strings.Contains(string(raw), "\"personas\": [\n    \"wojtek-club\"\n  ],\n  \"active\": \"wojtek-club\",\n  \"hotkey\"") {
		t.Errorf("config.json:\n%s", raw)
	}
	// Esc leaves the page for the list, a second one the popup; the words
	// are forgotten with the page.
	row(SetWords)
	m.SettingsEnter()
	m.Escape()
	if m.Escape() || m.Mode != List {
		t.Errorf("Esc on the page: mode %d", m.Mode)
	}
	m.Command('S')
	if m.Set.Words != nil {
		t.Error("the recovery words were kept for the next visit")
	}
	// A persona that is listed and then removed is no longer listed.
	m.Escape()
	m.Open(cfg().Personas)
	m.CyclePersona()
	if m.Persona != "wojtek-club" {
		t.Fatalf("listing %q", m.Persona)
	}
	m.Command('S')
	row(SetNewPersona)
	m.SettingsEnter()
	m.SetEdit("other")
	m.SettingsEnter()
	m.Set.Selected = 0
	m.SettingsDelete()
	m.Escape()
	if m.Persona != "" || len(m.Entries) != 2 {
		t.Errorf("after the listed persona was removed: %q, %v", m.Persona, numbers(m))
	}
}
