// Package store keeps the clipboard history: one SQLite database, encrypted
// as a whole, with a full-text index, and one PNG file per picture beside it.
//
// Every copy is its own entry. Nothing is stored once and shared: deleting an
// entry removes its row, its index terms and its picture file.
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/ncruces/go-sqlite3"
	"github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
	_ "github.com/ncruces/go-sqlite3/vfs/adiantum" // the encrypting file layer

	"github.com/wjk22/neo-clipboard/internal/query"
	"github.com/wjk22/neo-clipboard/internal/secret"
)

// The kinds of entry, shown as a word and stored as a #type: tag. Beside it
// an entry has the #app: tag of the program it was copied from, and a text
// whose format is plain to see has a #format: tag.
const (
	Text    = "text"
	Picture = "picture"
	Link    = "link"   // a lone URL
	File    = "file"   // paths of copied files, one per line; the files are never copied
	Secret  = "secret" // a text that looks like a key, token or password
)

// SecretTag marks an entry as confidential, whatever its kind.
const SecretTag = "secret"

// PinTag keeps an entry at the top of the popup's list, and in the history
// however old it is. It is a tag like any other: whoever gives it pins the
// entry, whoever takes it off unpins it.
const PinTag = "pin"

// KeepTag keeps an entry in the history however old it is: what deletes the
// entries that are older than the settings keep them passes over it. It is a
// tag like any other, and no lock: the entry is moved to the trash and
// deleted like every other.
const KeepTag = "keep"

// trashTag is on an entry that was moved to the trash. It is nclip's own and
// is never shown: an entry says that it is there with Trashed, and nobody
// gives or takes the tag by its name.
const trashTag = "trash"

const (
	dbName    = "history.db"
	imagesDir = "images"
	schema    = 5
)

// MaxText is the longest text the history keeps, in bytes of UTF-8: 1 MB. A
// longer one is not recorded, whether it was copied or came through a pipe.
const MaxText = 1 << 20

var (
	// ErrWrongKey: the database is there but this key doesn't open it.
	ErrWrongKey = errors.New("the key doesn't open this history")
	// ErrNotFound: there is no entry with that number.
	ErrNotFound = errors.New("no such entry")
	// ErrTooLong: a text is over MaxText.
	ErrTooLong = errors.New("the text is over 1 MB, and nclip keeps texts up to 1 MB")
)

// Entry is one copy.
type Entry struct {
	ID      int64
	At      time.Time
	Kind    string
	Copier  string // who copied it: a persona or an AI
	App     string // the program that owned the clipboard
	Title   string // the title of the window in front
	Content string // the text, the URL, or the paths one per line; empty for a picture
	Text    string // what is written in a picture, as it was read off it
	Read    bool   // a picture was looked at for its text; one without any has none
	Lines   int
	File    string // a picture's file, relative to the history's folder, with slashes
	Width   int
	Height  int
	Tags    []string // sorted; includes app: and type:
	Trashed bool     // it was moved to the trash
}

// Number is an entry number as people see it: five hex digits.
func Number(id int64) string { return fmt.Sprintf("%05x", id) }

// Secret reports whether the entry is tagged #secret.
func (e Entry) Secret() bool { return slices.Contains(e.Tags, SecretTag) }

// Pinned reports whether the entry is tagged #pin.
func (e Entry) Pinned() bool { return slices.Contains(e.Tags, PinTag) }

// Store is an open history.
type Store struct {
	db  *sql.DB
	dir string
}

// KindLabel is the entry's type as it is shown: the kind, and for a text of
// three lines or more its line count, as in text:148.
func (e Entry) KindLabel() string {
	if e.Lines >= 3 && e.Kind != File {
		return e.Kind + ":" + strconv.Itoa(e.Lines)
	}
	return e.Kind
}

// Summary is the start of the entry on one line: a text with its line breaks
// taken out, the first of several file paths, and for a picture the window
// it was taken from and its size. It shows a secret whole; mask it first.
func (e Entry) Summary() string {
	switch e.Kind {
	case Picture:
		size := fmt.Sprintf("%d×%d", e.Width, e.Height)
		if e.Title == "" {
			return size
		}
		return e.Title + " · " + size
	case File:
		first, _, _ := strings.Cut(e.Content, "\n")
		if e.Lines > 1 {
			return fmt.Sprintf("%s (+%d more)", first, e.Lines-1)
		}
		return first
	}
	// Only the start is needed; a long text is not walked to its end.
	head := e.Content
	if len(head) > 2000 {
		head = strings.ToValidUTF8(head[:2000], "")
	}
	return strings.Join(strings.Fields(head), " ")
}

// Exists reports whether a history database is in dir.
func Exists(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, dbName))
	return err == nil
}

// Open opens the history in dir with its 32-byte key, creating it if there
// is none yet.
func Open(dir string, key []byte) (*Store, error) {
	if len(key) != 32 {
		return nil, fmt.Errorf("a key has 32 bytes, not %d", len(key))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	name := "file:" + (&url.URL{Path: filepath.ToSlash(filepath.Join(dir, dbName))}).EscapedPath() + "?vfs=adiantum"
	db, err := driver.Open(name, func(c *sqlite3.Conn) error {
		// The key comes first: nothing can be read before it is set.
		err := c.Exec(`PRAGMA hexkey='` + hex.EncodeToString(key) + `';
			PRAGMA busy_timeout=10000;
			PRAGMA temp_store=memory;
			PRAGMA secure_delete=on`)
		if err != nil {
			return err
		}
		return fts5.Register(c)
	})
	if err != nil {
		return nil, err
	}
	// nclipd and nclip share the file; inside one program one connection is enough.
	db.SetMaxOpenConns(1)
	s := &Store{db: db, dir: dir}
	if err := s.init(); err != nil {
		db.Close()
		if errors.Is(err, sqlite3.NOTADB) {
			return nil, ErrWrongKey
		}
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) init() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	switch {
	case version == schema:
		return nil
	case version > schema:
		return fmt.Errorf("this history was written by a newer nclip (format %d, this one knows %d)", version, schema)
	case version > 0:
		// An older history is brought up one format at a time. Format 2 has
		// the text of pictures; format 3 has the HTML and RTF a copy came
		// with beside its text.
		//
		// Format 4 has no picture that counts as read which nobody read. An
		// nclip before it noted a picture as looked at, without text, also
		// where Windows had no language to read it in, and such a picture
		// can't be told from one in which nothing is written. So every
		// picture without text is one that was not looked at again, once:
		// it keeps its tags, it is kept from AIs as an unread picture is,
		// and the reader looks at it anew. One that has no text gets none
		// again.
		//
		// Format 5 knows when a tag was given: the pins are in the order they
		// were pinned in, and the trash knows how long an entry has been in
		// it. The tags of before have no time.
		steps := map[int]string{
			1: `ALTER TABLE entries ADD COLUMN text TEXT`,
			2: `ALTER TABLE entries ADD COLUMN html BLOB; ALTER TABLE entries ADD COLUMN rtf BLOB`,
			3: `UPDATE entries SET text = NULL WHERE kind = 'picture' AND text = ''`,
			4: `ALTER TABLE tags ADD COLUMN at INTEGER NOT NULL DEFAULT 0`,
		}
		for ; version < schema; version++ {
			if _, err := s.db.Exec(`BEGIN IMMEDIATE; ` + steps[version] + `; PRAGMA user_version=` + strconv.Itoa(version+1) + `; COMMIT`); err != nil {
				s.db.Exec(`ROLLBACK`)
				return err
			}
		}
		return nil
	}
	_, err := s.db.Exec(`
		BEGIN IMMEDIATE;
		CREATE TABLE IF NOT EXISTS entries (
			id      INTEGER PRIMARY KEY AUTOINCREMENT, -- never reused: a deleted entry leaves a gap
			at      INTEGER NOT NULL,                  -- when it was copied, Unix milliseconds
			kind    TEXT NOT NULL,
			copier  TEXT NOT NULL,
			app     TEXT NOT NULL,
			title   TEXT NOT NULL,
			content TEXT NOT NULL,
			lines   INTEGER NOT NULL,
			file    TEXT,
			width   INTEGER NOT NULL DEFAULT 0,
			height  INTEGER NOT NULL DEFAULT 0,
			hash    BLOB NOT NULL,                     -- SHA-256 of the content: finds earlier copies, for their tags
			text    TEXT,                              -- what is written in a picture; NULL until it was looked at
			html    BLOB,                              -- the copy as "HTML Format", if it came with one
			rtf     BLOB                               -- the copy as "Rich Text Format", if it came with one
		);
		CREATE INDEX IF NOT EXISTS entries_at ON entries(at);
		CREATE INDEX IF NOT EXISTS entries_hash ON entries(hash);
		CREATE INDEX IF NOT EXISTS entries_copier ON entries(copier, id);
		CREATE TABLE IF NOT EXISTS tags (
			tag   TEXT NOT NULL,
			entry INTEGER NOT NULL,
			at    INTEGER NOT NULL DEFAULT 0,        -- when the tag was given, Unix microseconds
			PRIMARY KEY (tag, entry)
		) WITHOUT ROWID;
		CREATE INDEX IF NOT EXISTS tags_entry ON tags(entry);
		CREATE VIRTUAL TABLE IF NOT EXISTS search USING fts5(
			content, title, tags,
			content='', contentless_delete=1,
			tokenize="unicode61 remove_diacritics 2"
		);
		PRAGMA user_version=` + strconv.Itoa(schema) + `;
		COMMIT`)
	return err
}

// New is a copy to be stored.
type New struct {
	At      time.Time
	Kind    string
	Copier  string
	App     string
	Title   string
	Content string
	PNG     []byte // a picture's file content
	Width   int
	Height  int
	HTML    []byte   // a text as the clipboard's "HTML Format", if the copy came with one
	RTF     []byte   // and as "Rich Text Format"
	Tags    []string // tags given with the copy, without the #
	Secret  bool     // something marked it as confidential
}

var lone = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://\S+$`)

// Classify says what kind of entry a copied text is. marked means the
// program that copied it flagged it as confidential, as password managers do.
func Classify(text string, marked bool) string {
	switch {
	case marked || secret.Detect(text):
		return Secret
	case lone.MatchString(strings.TrimSpace(text)):
		return Link
	}
	return Text
}

// CleanTag brings a tag into its stored form: lower case, no sign. Tags have
// no spaces, and the app:, type: and format: families belong to nclip, as
// does the tag of the trash.
func CleanTag(tag string) (string, error) {
	tag = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#"))
	switch {
	case tag == "" || strings.ContainsFunc(tag, unicode.IsSpace):
		return "", fmt.Errorf("%q is not a tag: a tag is one word", tag)
	case strings.HasPrefix(tag, "app:") || strings.HasPrefix(tag, "type:") || strings.HasPrefix(tag, "format:"):
		return "", fmt.Errorf("#%s: nclip sets #app:, #type: and #format: itself", tag)
	case tag == trashTag:
		return "", fmt.Errorf("#%s is nclip's own: Del in the popup moves an entry to the trash", tag)
	}
	return tag, nil
}

// tagTime is the time a tag is given at, as the tags table keeps it.
func tagTime() int64 { return time.Now().UnixMicro() }

// Add stores a copy as a new entry. Tags that earlier copies of the same
// content carry go onto the new one; not #pin and #keep, which are about
// the one entry, its place and how long it stays, so that a kept address
// copied fifty times is one kept entry and not fifty; and not the trash: a
// new copy of something that was thrown away is a new copy. A text over
// MaxText is not stored.
func (s *Store) Add(n New) (Entry, error) {
	if len(n.Content) > MaxText {
		return Entry{}, ErrTooLong
	}
	e := Entry{
		At: n.At.Truncate(time.Millisecond), Kind: n.Kind, Copier: strings.ToLower(n.Copier),
		App: n.App, Title: n.Title, Content: n.Content, Width: n.Width, Height: n.Height,
	}
	hash := sha256.Sum256([]byte(n.Content))
	switch e.Kind {
	case Picture:
		hash = sha256.Sum256(n.PNG)
	case File:
		e.Lines = len(strings.Split(e.Content, "\n"))
	default:
		e.Lines = strings.Count(strings.TrimSuffix(strings.ReplaceAll(e.Content, "\r\n", "\n"), "\n"), "\n") + 1
	}
	tags := map[string]bool{"type:" + e.Kind: true}
	if e.App != "" {
		tags["app:"+e.App] = true
	}
	if e.Kind == Text {
		if format := Format(e.Content); format != "" {
			tags["format:"+format] = true
		}
	}
	if n.Secret || e.Kind == Secret {
		tags[SecretTag] = true
	}
	for _, t := range n.Tags {
		t, err := CleanTag(t)
		if err != nil {
			return Entry{}, err
		}
		tags[t] = true
	}

	tx, err := s.db.Begin()
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT DISTINCT t.tag FROM entries e JOIN tags t ON t.entry = e.id
		WHERE e.hash = ? AND t.tag NOT LIKE 'app:%' AND t.tag NOT LIKE 'type:%' AND t.tag NOT LIKE 'format:%'
			AND t.tag NOT IN (?, ?, ?)`, hash[:], trashTag, PinTag, KeepTag)
	if err != nil {
		return Entry{}, err
	}
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return Entry{}, err
		}
		tags[t] = true
	}
	if err := rows.Close(); err != nil {
		return Entry{}, err
	}
	// A form that is not there is NULL, not an empty value.
	form := func(b []byte) any {
		if len(b) == 0 || e.Kind == Picture || e.Kind == File {
			return nil
		}
		return b
	}
	res, err := tx.Exec(`INSERT INTO entries(at, kind, copier, app, title, content, lines, width, height, hash, html, rtf)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, e.At.UnixMilli(), e.Kind, e.Copier, e.App, e.Title, e.Content, e.Lines, e.Width, e.Height, hash[:], form(n.HTML), form(n.RTF))
	if err != nil {
		return Entry{}, err
	}
	if e.ID, err = res.LastInsertId(); err != nil {
		return Entry{}, err
	}
	for t := range tags {
		e.Tags = append(e.Tags, t)
		if _, err := tx.Exec(`INSERT INTO tags(tag, entry, at) VALUES(?,?,?)`, t, e.ID, tagTime()); err != nil {
			return Entry{}, err
		}
	}
	slices.Sort(e.Tags)
	if err := index(tx, e); err != nil {
		return Entry{}, err
	}
	if e.Kind == Picture {
		// One folder for each month. The name carries the time and the
		// number, so the folder sorts by time.
		at := e.At.Local()
		e.File = path.Join(imagesDir, at.Format("2006/01"), at.Format("2006-01-02 15-04-05 ")+Number(e.ID)+".png")
		if _, err := tx.Exec(`UPDATE entries SET file = ? WHERE id = ?`, e.File, e.ID); err != nil {
			return Entry{}, err
		}
		full := s.Path(e)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			return Entry{}, err
		}
		if err := os.WriteFile(full, n.PNG, 0o600); err != nil {
			os.Remove(full)
			return Entry{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		if e.File != "" {
			os.Remove(s.Path(e))
		}
		return Entry{}, err
	}
	return e, nil
}

// index writes an entry's row in the full-text index, replacing the old one.
// A picture's content there is the text that is written in it. A secret is
// found by its tags, its app and its window title, never by its content.
func index(tx *sql.Tx, e Entry) error {
	if _, err := tx.Exec(`DELETE FROM search WHERE rowid = ?`, e.ID); err != nil {
		return err
	}
	content := e.Content
	if e.Kind == Picture {
		content = e.Text
	}
	if e.Secret() {
		content = ""
	}
	_, err := tx.Exec(`INSERT INTO search(rowid, content, title, tags) VALUES(?,?,?,?)`,
		e.ID, content, e.Title, strings.Join(e.Tags, " "))
	return err
}

// Path is where a picture entry's file is.
func (s *Store) Path(e Entry) string { return filepath.Join(s.dir, filepath.FromSlash(e.File)) }

// Filter is a search.
type Filter struct {
	query.Query
	Kind       string // only this kind
	Copier     string // only what exactly this name copied, personas of it not included
	Before     int64  // only entries older than this number, to read on from where a list ended
	HideSecret bool   // leave out everything tagged #secret
	HideUnread bool   // leave out the pictures that were not looked at for their text yet: one of them may be a secret
	Trash      bool   // what is in the trash, and nothing else; without it, what is not
	Pins       Pins   // the pinned entries alone, or all but them
	Limit      int

	all bool // in the trash or not: an entry by its number
}

// Pins says what a filter does about the entries tagged #pin.
type Pins int

const (
	PinsAmong Pins = iota // they are entries like the others, each in its place by its number
	PinsOnly              // only they, the most recently pinned first
	PinsOut               // all but they
)

// Find returns the entries a filter asks for, newest first.
func (s *Store) Find(f Filter) ([]Entry, error) { return findIn(s.db, f) }

// findIn is Find on the database or inside a transaction.
func findIn(db interface {
	Query(query string, args ...any) (*sql.Rows, error)
}, f Filter) ([]Entry, error) {
	where, args := []string{"1"}, []any{}
	add := func(cond string, a ...any) {
		where = append(where, cond)
		args = append(args, a...)
	}
	if len(f.Words) > 0 {
		terms := make([]string, len(f.Words))
		for i, w := range f.Words {
			terms[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"*`
		}
		add(`e.id IN (SELECT rowid FROM search WHERE search MATCH ?)`, strings.Join(terms, " "))
	}
	for _, t := range f.Tags {
		if t == trashTag {
			add(`0`) // nobody's to ask for by its name
			continue
		}
		add(`EXISTS (SELECT 1 FROM tags t WHERE t.tag = ? AND t.entry = e.id)`, t)
	}
	for _, c := range f.Copiers {
		// "wojtek" is wojtek and every wojtek-… persona; '.' follows '-'.
		add(`(e.copier = ? OR (e.copier >= ? AND e.copier < ?))`, c, c+"-", c+".")
	}
	for _, sp := range f.Spans {
		add(`e.at >= ? AND e.at < ?`, sp.From.UnixMilli(), sp.To.UnixMilli())
	}
	if len(f.Numbers) > 0 {
		marks := make([]string, len(f.Numbers))
		for i, n := range f.Numbers {
			marks[i] = "?"
			args = append(args, n)
		}
		where = append(where, `e.id IN (`+strings.Join(marks, ",")+`)`)
	}
	if f.Kind != "" {
		add(`e.kind = ?`, f.Kind)
	}
	if f.Copier != "" {
		add(`e.copier = ?`, f.Copier)
	}
	if f.Before > 0 {
		add(`e.id < ?`, f.Before)
	}
	if f.HideSecret {
		add(`NOT EXISTS (SELECT 1 FROM tags t WHERE t.tag = '` + SecretTag + `' AND t.entry = e.id)`)
	}
	if f.HideUnread {
		add(`NOT (e.kind = ? AND e.text IS NULL)`, Picture)
	}
	const tagged = `EXISTS (SELECT 1 FROM tags t WHERE t.tag = ? AND t.entry = e.id)`
	switch {
	case f.all:
	case f.Trash:
		add(tagged, trashTag)
	default:
		add(`NOT `+tagged, trashTag)
	}
	order := `e.id DESC`
	switch f.Pins {
	case PinsOnly:
		add(tagged, PinTag)
		order = `(SELECT t.at FROM tags t WHERE t.tag = '` + PinTag + `' AND t.entry = e.id) DESC, e.id DESC`
	case PinsOut:
		add(`NOT `+tagged, PinTag)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 20
	}
	rows, err := db.Query(`SELECT e.id, e.at, e.kind, e.copier, e.app, e.title, e.content, e.lines,
		coalesce(e.file, ''), e.width, e.height, coalesce(e.text, ''), e.text IS NOT NULL FROM entries e WHERE `+strings.Join(where, " AND ")+
		` ORDER BY `+order+` LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	at := map[int64]int{}
	for rows.Next() {
		var e Entry
		var ms int64
		if err := rows.Scan(&e.ID, &ms, &e.Kind, &e.Copier, &e.App, &e.Title, &e.Content, &e.Lines, &e.File, &e.Width, &e.Height, &e.Text, &e.Read); err != nil {
			return nil, err
		}
		e.At = time.UnixMilli(ms)
		at[e.ID] = len(out)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return nil, err
	}
	rows.Close()
	// The tags of what is shown, in one statement.
	ids := make([]string, len(out))
	for i, e := range out {
		ids[i] = strconv.FormatInt(e.ID, 10)
	}
	tags, err := db.Query(`SELECT entry, tag FROM tags WHERE entry IN (` + strings.Join(ids, ",") + `) ORDER BY tag`)
	if err != nil {
		return nil, err
	}
	defer tags.Close()
	for tags.Next() {
		var id int64
		var t string
		if err := tags.Scan(&id, &t); err != nil {
			return nil, err
		}
		if t == trashTag {
			out[at[id]].Trashed = true // said so, and never shown as a tag
			continue
		}
		out[at[id]].Tags = append(out[at[id]].Tags, t)
	}
	return out, tags.Err()
}

// Get returns one entry by its number, in the trash or not: Trashed says
// which.
func (s *Store) Get(id int64) (Entry, error) {
	found, err := s.Find(Filter{Query: query.Query{Numbers: []int64{id}}, Limit: 1, all: true})
	if err != nil {
		return Entry{}, err
	}
	if len(found) == 0 {
		return Entry{}, ErrNotFound
	}
	return found[0], nil
}

// Rich returns the HTML and the RTF a copied text came with: what a program
// like Excel or Word put on the clipboard beside the plain text, kept as it
// was, to be given back with it. Either is nil if the copy had none.
func (s *Store) Rich(id int64) (html, rtf []byte, err error) {
	err = s.db.QueryRow(`SELECT html, rtf FROM entries WHERE id = ?`, id).Scan(&html, &rtf)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return html, rtf, err
}

// Unread is the newest picture that was not looked at for its text yet;
// with a number, the newest of those older than that entry.
func (s *Store) Unread(before int64) (e Entry, found bool, err error) {
	var id int64
	err = s.db.QueryRow(`SELECT id FROM entries WHERE kind = ? AND text IS NULL AND (? = 0 OR id < ?) ORDER BY id DESC LIMIT 1`,
		Picture, before, before).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Entry{}, false, nil
	}
	if err == nil {
		e, err = s.Get(id)
	}
	return e, err == nil, err
}

// SetText stores what is written in a picture, as it was read off it, and
// returns the entry as it is afterwards; no text at all says that the
// picture was looked at and has none. The text is treated as a copied text
// is: one that looks like a secret makes the picture #secret, and a secret's
// text is not in the search index. A picture is read once: when it has a
// reading already, that one stays, and the entry is returned as it is.
func (s *Store) SetText(id int64, text string) (Entry, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback()
	found, err := findIn(tx, Filter{Query: query.Query{Numbers: []int64{id}}, Kind: Picture, Limit: 1, all: true})
	if err != nil {
		return Entry{}, err
	}
	if len(found) == 0 {
		return Entry{}, ErrNotFound
	}
	e := found[0]
	if e.Read {
		return e, nil
	}
	e.Text, e.Read = text, true
	if _, err := tx.Exec(`UPDATE entries SET text = ? WHERE id = ?`, text, id); err != nil {
		return Entry{}, err
	}
	if secret.Detect(text) && !e.Secret() {
		if _, err := tx.Exec(`INSERT INTO tags(tag, entry, at) VALUES(?,?,?)`, SecretTag, id, tagTime()); err != nil {
			return Entry{}, err
		}
		e.Tags = append(e.Tags, SecretTag)
		slices.Sort(e.Tags)
	}
	if err := index(tx, e); err != nil {
		return Entry{}, err
	}
	return e, tx.Commit()
}

// Tags lists the tags people have given, the most used first. The tags
// nclip sets itself, #app:, #type: and #format:, are not among them, nor is
// the one of the trash.
func (s *Store) Tags() ([]string, error) {
	rows, err := s.db.Query(`SELECT tag FROM tags
		WHERE tag NOT LIKE 'app:%' AND tag NOT LIKE 'type:%' AND tag NOT LIKE 'format:%' AND tag <> ?
		GROUP BY tag ORDER BY count(*) DESC, tag`, trashTag)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Fixed reports whether a tag, in its stored form, is one that stays on its
// entry whatever is asked: #app: and #type: say where the entry came from
// and what it is.
func Fixed(tag string) bool {
	return strings.HasPrefix(tag, "app:") || strings.HasPrefix(tag, "type:")
}

// Tag adds tags to an entry and returns it as it is afterwards.
func (s *Store) Tag(id int64, tags []string) (Entry, error) {
	clean := make([]string, len(tags))
	for i, t := range tags {
		var err error
		if clean[i], err = CleanTag(t); err != nil {
			return Entry{}, err
		}
	}
	return s.retag(id, func(has []string) ([]string, error) { return append(has, clean...), nil })
}

// Untag takes tags off an entry and returns it as it is afterwards. #secret
// comes off like any other tag, and so does a #format: tag that is wrong.
// #app: and #type: stay. A tag the entry does not have is no error.
func (s *Store) Untag(id int64, tags []string) (Entry, error) {
	off := make([]string, len(tags))
	for i, t := range tags {
		off[i] = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if Fixed(off[i]) {
			return Entry{}, fmt.Errorf("#%s stays: #app: and #type: can't be taken off", off[i])
		}
	}
	return s.retag(id, func(has []string) ([]string, error) {
		return slices.DeleteFunc(has, func(t string) bool { return slices.Contains(off, t) }), nil
	})
}

// Retag adds tags to an entry and takes others off, in one step, and returns
// the entry as it is afterwards. It is the edit of someone who looked at the
// entry's tags, typed these and deleted those: nothing else is touched, so
// a tag that came onto the entry meanwhile, which they never saw, stays. A
// picture can turn #secret that way while its tags are being edited.
//
// Adding is as with Tag, except that a tag the entry has by now is no
// error, whatever it is. Taking off is as with Untag.
func (s *Store) Retag(id int64, add, off []string) (Entry, error) {
	plain := func(t string) string { return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#")) }
	gone := make([]string, len(off))
	for i, t := range off {
		if gone[i] = plain(t); Fixed(gone[i]) {
			return Entry{}, fmt.Errorf("#%s stays: #app: and #type: can't be taken off", gone[i])
		}
	}
	return s.retag(id, func(has []string) ([]string, error) {
		want := slices.DeleteFunc(has, func(t string) bool { return slices.Contains(gone, t) })
		for _, t := range add {
			stored := plain(t)
			if !slices.Contains(want, stored) {
				var err error
				if stored, err = CleanTag(t); err != nil {
					return nil, err
				}
			}
			want = append(want, stored)
		}
		return want, nil
	})
}

// retag changes the tags of an entry to what change makes of the ones it
// has, and returns it as it is afterwards. A tag named twice counts once.
//
// The entry is read inside the transaction that writes: nclip and nclipd
// tag the same history, and what one of them did in between, another tag or
// a delete, must be seen here. The search index follows: a secret's content
// is not in it, so the content of an entry that is no secret any more is
// found again, and that of a new secret no longer.
func (s *Store) retag(id int64, change func(has []string) ([]string, error)) (Entry, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Entry{}, err
	}
	defer tx.Rollback()
	found, err := findIn(tx, Filter{Query: query.Query{Numbers: []int64{id}}, Limit: 1, all: true})
	if err != nil {
		return Entry{}, err
	}
	if len(found) == 0 {
		return Entry{}, ErrNotFound
	}
	e := found[0]
	want, err := change(slices.Clone(e.Tags))
	if err != nil {
		return Entry{}, err
	}
	slices.Sort(want)
	want = slices.Compact(want)
	for _, t := range e.Tags {
		if !slices.Contains(want, t) {
			if _, err := tx.Exec(`DELETE FROM tags WHERE tag = ? AND entry = ?`, t, id); err != nil {
				return Entry{}, err
			}
		}
	}
	for _, t := range want {
		if !slices.Contains(e.Tags, t) {
			if _, err := tx.Exec(`INSERT INTO tags(tag, entry, at) VALUES(?,?,?)`, t, id, tagTime()); err != nil {
				return Entry{}, err
			}
		}
	}
	e.Tags = want
	if err := index(tx, e); err != nil {
		return Entry{}, err
	}
	return e, tx.Commit()
}

// Pictures is the folder the pictures are in, as plain PNG files.
func (s *Store) Pictures() string { return filepath.Join(s.dir, imagesDir) }

// Relabel makes the copies of one copier another's: a persona got a new
// name, and its copies go along.
func (s *Store) Relabel(from, to string) error {
	_, err := s.db.Exec(`UPDATE entries SET copier = ? WHERE copier = ?`, to, from)
	return err
}

// Trash moves an entry to the trash: it stays in the history's file, with
// its number, its tags and its picture, and is in no list and no search but
// the trash's own, until Restore brings it back or it is deleted for good.
// One that is there already stays there, since when it was.
func (s *Store) Trash(id int64) error {
	res, err := s.db.Exec(`INSERT OR IGNORE INTO tags(tag, entry, at) SELECT ?, id, ? FROM entries WHERE id = ?`, trashTag, tagTime(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.Get(id); err != nil {
			return err
		}
	}
	return nil
}

// Restore takes an entry out of the trash again, as it was.
func (s *Store) Restore(id int64) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM tags WHERE tag = ? AND entry = ?`, trashTag, id)
	return err
}

// Empty deletes for good what was moved to the trash before a time, picture
// files included, and returns how many entries that were; with the zero
// time, all that is in the trash. What was restored meanwhile stays.
func (s *Store) Empty(before time.Time) (int, error) {
	in, args := `tags.tag = ?`, []any{trashTag}
	if !before.IsZero() {
		in, args = in+` AND tags.at < ?`, append(args, before.UnixMicro())
	}
	return s.deleteAll(`EXISTS (SELECT 1 FROM tags WHERE tags.entry = entries.id AND `+in+`)`, args...)
}

// Expire deletes for good the entries that were copied before a time, and
// returns how many. Those tagged #keep or #pin stay, whatever their age, and
// so does the trash: that is emptied by hand.
func (s *Store) Expire(before time.Time) (int, error) {
	return s.deleteAll(`entries.at < ?
		AND NOT EXISTS (SELECT 1 FROM tags WHERE tags.entry = entries.id AND tags.tag IN (?, ?, ?))`,
		before.UnixMilli(), KeepTag, PinTag, trashTag)
}

// deleteAll deletes the entries a condition holds for, the oldest numbers
// first, and returns how many it deleted.
//
// The history is going through them for a while, and nclip and nclipd go on
// working with it: an entry gets #keep or #pin, or comes back from the
// trash, after it was picked here. So the condition is asked again for each
// entry, in the transaction that deletes it, and one it holds for no longer
// is left alone.
func (s *Store) deleteAll(where string, args ...any) (int, error) {
	rows, err := s.db.Query(`SELECT id FROM entries WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		gone, err := s.deleteIf(id, where, args...)
		if err != nil {
			return n, err
		}
		if gone {
			n++
		}
	}
	return n, nil
}

// Delete removes an entry for good, with its picture file, whatever its
// tags.
func (s *Store) Delete(id int64) error {
	gone, err := s.deleteIf(id, `1`)
	if err == nil && !gone {
		err = ErrNotFound
	}
	return err
}

// deleteIf removes an entry for good if a condition holds for it, and tells
// whether it did; it does not for an entry that is not there.
//
// The entry's row goes first, and with the condition: the transaction's
// first statement writes, so it has the history to itself from there on,
// and the condition is answered by what is in it then. The picture file
// goes when all of that is committed, and not before: a file is not taken
// from an entry that stays.
func (s *Store) deleteIf(id int64, where string, args ...any) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var file sql.NullString
	err = tx.QueryRow(`DELETE FROM entries WHERE id = ? AND `+where+` RETURNING file`, append([]any{id}, args...)...).Scan(&file)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, q := range []string{
		`DELETE FROM search WHERE rowid = ?`,
		`DELETE FROM tags WHERE entry = ?`,
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	if file.String != "" {
		s.removeFile(filepath.Join(s.dir, filepath.FromSlash(file.String)))
	}
	return true, nil
}

// removeFile deletes a picture and the date folders it leaves empty.
func (s *Store) removeFile(full string) {
	os.Remove(full)
	root := filepath.Join(s.dir, imagesDir)
	for dir := filepath.Dir(full); dir != root && strings.HasPrefix(dir, root); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil { // not empty
			break
		}
	}
}

var pictureName = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d-\d\d-\d\d ([0-9a-f]{5,})\.png$`)

// Sweep removes picture files that belong to no entry, as a crash between
// writing a file and saving its entry can leave them. Files nclip did not
// name are left alone. It returns how many it removed.
func (s *Store) Sweep() (int, error) {
	root := filepath.Join(s.dir, imagesDir)
	removed := 0
	err := filepath.WalkDir(root, func(full string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		m := pictureName.FindStringSubmatch(d.Name())
		if d.IsDir() || m == nil {
			return nil
		}
		id, err := strconv.ParseInt(m[1], 16, 64)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(s.dir, full)
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM entries WHERE id = ? AND file = ?`, id, filepath.ToSlash(rel)).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			s.removeFile(full)
			removed++
		}
		return nil
	})
	return removed, err
}
