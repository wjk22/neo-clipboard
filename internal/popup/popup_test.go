package popup

import (
	"fmt"
	"image"
	"reflect"
	"strings"
	"testing"
	"time"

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
	if m.Line(e) != "ghp_…4a" || m.Text(e) != "ghp_…4a" {
		t.Errorf("a secret shows as %q", m.Line(e))
	}
	m.Command('R')
	if m.Line(e) != token || m.Text(e) != token {
		t.Errorf("revealed: %q", m.Line(e))
	}
	m.Command('P') // revealed in the preview too, for this use of the popup
	if m.Text(e) != token {
		t.Error("the preview masks a revealed secret")
	}
	m.Command('R')
	if m.Text(e) != "ghp_…4a" {
		t.Error("a second R should hide it again")
	}
	m.Command('R')
	m.Open(nil)
	if m.Line(e) != "ghp_…4a" {
		t.Error("revealed for longer than one use of the popup")
	}
	m.Command('R')
	if !strings.Contains(m.Note, "none") {
		t.Errorf("R on an ordinary entry: %q", m.Note)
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
	if rest, offers := m.Completion(); rest != "" || offers != nil {
		t.Errorf("offers before anything is typed: %q %v", rest, offers)
	}
	m.SetTag("In")
	// The most used first; a tag the entry has is not offered.
	if rest, offers := m.Completion(); rest != "voice" || !reflect.DeepEqual(offers, []string{"invoice"}) {
		t.Errorf("in → %q %v", rest, offers)
	}
	m.Complete()
	if m.Tag != "invoice" {
		t.Errorf("completed to %q", m.Tag)
	}
	m.SetTag("invoice #e")
	if rest, _ := m.Completion(); rest != "rror" {
		t.Errorf("second word → %q", rest)
	}
	m.SetTag("invoice #newtag ")
	if rest, _ := m.Completion(); rest != "" {
		t.Errorf("after a space → %q", rest)
	}
	m.SetTag("invoice #newtag")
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
	if m.Tag != "" {
		t.Errorf("the tag line kept %q", m.Tag)
	}
	m.SetTag("app:evil")
	m.ApplyTag()
	if m.Mode != Tagging || !strings.Contains(m.Note, "#app:") {
		t.Errorf("a reserved tag: mode %d, %q", m.Mode, m.Note)
	}
	m.SetTag("")
	m.ApplyTag()
	if m.Mode != Preview {
		t.Error("an empty tag line should just close")
	}
	// Tagging something #secret masks it at once.
	m.Escape()
	m.Command('T')
	m.SetTag("secret")
	m.ApplyTag()
	if e, _ := m.Current(); m.Line(e) != "the …ag" {
		t.Errorf("after #secret: %q", m.Line(e))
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

func TestPreviewPlace(t *testing.T) {
	left, right := image.Rect(0, 0, 2560, 1400), image.Rect(2560, 0, 4480, 1040)
	screens := map[string]image.Rectangle{"left": left, "right": right}

	// Nothing remembered: most of the popup's screen, in its middle.
	frame, work := Frame(Place{}, left, screens)
	if want := image.Rect(154, 84, 2406, 1316); frame != want || work != left {
		t.Fatalf("the default frame is %v on %v", frame, work)
	}
	// A short line gives a small window, in the middle.
	small := Fit(frame, work, image.Pt(520, 110)) // any small size
	if want := image.Rect(1020, 645, 1540, 755); small != want {
		t.Errorf("a short line: %v", small)
	}
	// A long text gets the frame and no more.
	if got := Fit(frame, work, image.Pt(9000, 9000)); got != frame {
		t.Errorf("a long text: %v", got)
	}

	// Dragged to the upper right corner: the next one opens around the same
	// point, and a larger one stays on the screen.
	found := small.Add(image.Pt(900, -600))
	frame = Moved(frame, small, found)
	if got := Fit(frame, work, image.Pt(520, 110)); got != found {
		t.Errorf("after a move the same content is at %v, not %v", got, found)
	}
	if got := Fit(frame, work, image.Pt(1600, 900)); !got.In(work) || got.Size() != image.Pt(1600, 900) || got.Max.X != work.Max.X || got.Min.Y != 0 {
		t.Errorf("a larger content after the move: %v", got)
	}
	// Resized: that is the frame from then on.
	resized := image.Rect(300, 200, 1500, 900)
	frame = Moved(frame, found, resized)
	if got := Fit(frame, work, image.Pt(9000, 9000)); got != resized {
		t.Errorf("after resizing a long text is at %v", got)
	}
	if got := Fit(frame, work, image.Pt(600, 100)); got != image.Rect(600, 500, 1200, 600) {
		t.Errorf("after resizing a short line is at %v", got)
	}

	// Remembered on the right screen, counted from its corner: it is used
	// from wherever the popup is, as long as that screen is there.
	place := Place{Screen: "right", Frame: image.Rect(100, 50, 1100, 850)}
	frame, work = Frame(place, left, screens)
	if frame != image.Rect(2660, 50, 3660, 850) || work != right {
		t.Errorf("remembered on the right screen: %v on %v", frame, work)
	}
	// That screen is gone: the middle of the popup's own.
	frame, work = Frame(place, left, map[string]image.Rectangle{"left": left})
	if frame != DefaultFrame(left) || work != left {
		t.Errorf("the remembered screen is gone: %v on %v", frame, work)
	}
	// The screen is smaller than it was: the frame is no larger than it,
	// and the window stays on it.
	tiny := image.Rect(2560, 0, 3360, 600)
	frame, work = Frame(place, left, map[string]image.Rectangle{"left": left, "right": tiny})
	if got := Fit(frame, work, image.Pt(9000, 9000)); !got.In(tiny) || got.Size() != image.Pt(800, 600) {
		t.Errorf("on a screen that became smaller: %v", got)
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
	// "pers"; a hidden picture can be revealed like any secret.
	pic := m.Entries[0]
	if line := m.Line(pic); !reflect.DeepEqual(m.MarksIn(pic, line), []Mark{{0, 4}}) || !m.Hidden(pic) {
		t.Errorf("the secret picture's line %q: marks %v, hidden %v", line, m.MarksIn(pic, line), m.Hidden(pic))
	}
	m.Command('R')
	if m.Hidden(pic) || m.Note != "" {
		t.Errorf("Shift+R on a secret picture: hidden %v, note %q", m.Hidden(pic), m.Note)
	}

	// The masked text starts with what the search asked for, by chance: it
	// is not marked. Revealed, it is text like any other.
	m.Move(1)
	text := m.Entries[1]
	if line := m.Line(text); line != "pers…ee" || m.MarksIn(text, line) != nil || m.MarksIn(text, m.Text(text)) != nil {
		t.Errorf("the masked secret %q is marked: %v", line, m.MarksIn(text, line))
	}
	m.Command('R')
	if line := m.Line(text); !reflect.DeepEqual(m.MarksIn(text, line), []Mark{{0, 4}}) {
		t.Errorf("the revealed secret %q: marks %v", line, m.MarksIn(text, line))
	}

	// Secret files: their paths are the secret, also in the details.
	m.SetQuery("#type:file")
	files, _ := m.Current()
	for _, d := range m.Details(files) {
		if strings.Contains(d.Value, "ed25519") || strings.Contains(d.Value, "id.pub") {
			t.Errorf("the details of secret files show %q", d.Value)
		}
	}
	m.Command('R')
	shown := false
	for _, d := range m.Details(files) {
		shown = shown || strings.Contains(d.Value, "id_ed25519")
	}
	if !shown {
		t.Error("the details of revealed secret files don't show their paths")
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

	// A secret picture's text is masked, in one piece and without marks,
	// until R reveals it.
	m.SetQuery("0x" + store.Number(login.ID))
	e, _ = m.Current()
	if !e.Secret() || m.Written(e) != "Logi…!x" || m.WrittenMarks(e, "Logi…!x") != nil {
		t.Fatalf("a secret picture's text: %q", m.Written(e))
	}
	if got := text(e); !reflect.DeepEqual(got, []string{"Text|Logi…!x|false"}) {
		t.Errorf("its details: %q", got)
	}
	m.Command('R')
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
