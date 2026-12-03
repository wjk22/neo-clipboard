// Package cli is the nclip command: list, search, store from a pipe, get,
// tag, delete, and the recovery words.
package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/wjk22/neo-clipboard/internal/app"
	"github.com/wjk22/neo-clipboard/internal/bip39"
	"github.com/wjk22/neo-clipboard/internal/query"
	"github.com/wjk22/neo-clipboard/internal/secret"
	"github.com/wjk22/neo-clipboard/internal/store"
)

// Env is the world one run of nclip sees.
type Env struct {
	Args   []string // without the program name
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	StdinPiped  bool // input comes from a pipe or a file
	OutTerminal bool // output goes to a terminal
	Width       int  // the terminal's width, 0 if unknown
	Color       bool // the terminal reads colour codes

	Home   string // the history's folder
	Getenv func(string) string
	Now    func() time.Time

	SetClipboard    func(text string, private bool) error
	Decode          func([]byte) string // piped bytes to text
	ForegroundTitle func() string
	StartWatcher    func()                           // start nclipd if it is installed beside nclip
	ReadText        func(png []byte) (string, error) // read what is written in a picture
}

const usage = `nclip finds what you copied.

  nclip                       the newest entries
  nclip <query>               search
  <command> | nclip [#tag …]  store what comes through the pipe, with these
                              tags, and put it on the clipboard
  nclip get <number>          print an entry; "last" is the newest
  nclip get --image last      the newest picture
  nclip get --text last       what is written in the newest picture
  nclip tag <number> #tag …   add tags to an entry
  nclip delete <number> …     delete entries for good
  nclip recovery              show the 24 recovery words of the history's key
  nclip recovery --copy       put them on the clipboard instead, kept out of
                              clipboard histories
  nclip restore               open the history on a new computer or Windows
                              login with the 24 recovery words

A query is made of
  words        each starts a word in the content, in what is written in a
               picture, in the window title or in a tag
  #tag         #invoice   #app:firefox   #type:picture   #format:json   #secret
  @copier      @wojtek finds wojtek and every wojtek-… persona; @kowalski
  @!date       @!today  @!yesterday  @!now-7d  @!now-2h  @!2026-12-02  @!2026-11
  0xnumber     0xa3f2 is entry 0a3f2
and every part must hold. Shells have their own use for # @ and !, so write a
backslash in front: nclip \#invoice \@!now-7d. In zsh and bash the ! needs
one too: \@\!now-7d. All of it works the same in cmd and PowerShell.

Options
  -n <count>     how many entries to show (20)
  -l             a second line per entry: who copied it, its tags, its window
  -o <file>      get: write the entry to a file instead of printing it
  --text         get: of a picture, what is written in it, as text
  --reveal       get: show a secret in full; a secret picture needs it
  --as <name>    say who you are for this call; AIs set NCLIP_AS instead
  --             everything after it is a search word: nclip -- get
  --version, --help

The history is in %LOCALAPPDATA%\nclip: history.db (encrypted) and images\.

nclipd records what you copy. It has an icon in the tray, and Ctrl+` + "`" + ` in any
program brings up its popup: type to search, Enter pastes.
`

// Exit codes.
const (
	ok      = 0
	failed  = 1 // an error, or nothing found
	misused = 2
)

type options struct {
	as      string
	limit   int
	long    bool
	out     string
	reveal  bool
	image   bool
	text    bool
	copy    bool
	help    bool
	version bool
	words   []string // what is not an option
	literal bool     // "--" was given: the first word is not a command
}

func parseOptions(args []string) (options, error) {
	o := options{}
	value := func(i *int, name string) (string, error) {
		if arg := args[*i]; strings.Contains(arg, "=") {
			return arg[strings.Index(arg, "=")+1:], nil
		}
		if *i+1 >= len(args) {
			return "", fmt.Errorf("%s needs a value", name)
		}
		*i++
		return args[*i], nil
	}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, _, _ := strings.Cut(arg, "=")
		var err error
		switch {
		case arg == "--":
			if len(o.words) == 0 {
				o.literal = true
			}
			o.words = append(o.words, args[i+1:]...)
			return o, nil
		case name == "--as":
			o.as, err = value(&i, "--as")
			if err == nil && app.CleanName(o.as) == "" {
				err = fmt.Errorf("--as %q is not a name", o.as)
			}
		case name == "-n":
			var v string
			if v, err = value(&i, "-n"); err == nil {
				if o.limit, err = strconv.Atoi(v); err != nil || o.limit < 1 {
					err = fmt.Errorf("-n takes a count, not %q", v)
				}
			}
		case name == "-o":
			o.out, err = value(&i, "-o")
		case arg == "-l":
			o.long = true
		case arg == "--reveal":
			o.reveal = true
		case arg == "--image":
			o.image = true
		case arg == "--text":
			o.text = true
		case arg == "--copy":
			o.copy = true
		case arg == "--help" || arg == "-h" || arg == "/?":
			o.help = true
		case arg == "--version":
			o.version = true
		case strings.HasPrefix(arg, "-") && len(arg) > 1:
			err = fmt.Errorf("unknown option %s (to search for it, write: nclip -- %s)", arg, arg)
		default:
			o.words = append(o.words, arg)
		}
		if err != nil {
			return o, err
		}
	}
	return o, nil
}

type run struct {
	Env
	o      options
	ai     bool   // the caller is an AI: secrets don't exist for it
	copier string // who copies in this call
}

// Run is one call of nclip; it returns the exit code.
func Run(env Env) int {
	r := run{Env: env}
	var err error
	if r.o, err = parseOptions(env.Args); err != nil {
		return r.misuse(err)
	}
	if r.o.help {
		fmt.Fprint(r.Stdout, usage)
		return ok
	}
	if r.o.version {
		fmt.Fprintln(r.Stdout, "nclip", app.Version)
		return ok
	}
	// Whoever names themselves is an AI; a person is the active persona.
	as := r.o.as
	if as == "" {
		as = r.Getenv("NCLIP_AS")
	}
	if r.copier = app.CleanName(as); r.copier != "" {
		r.ai = true
	} else if as != "" {
		return r.misuse(fmt.Errorf("NCLIP_AS=%q is not a name", as))
	} else {
		r.copier = app.LoadConfig(r.Home).Active
	}

	command := ""
	if len(r.o.words) > 0 && !r.o.literal {
		command = r.o.words[0]
	}
	switch command {
	case "recovery":
		return r.recovery()
	case "restore":
		return r.restore()
	}
	s, err := app.OpenStore(r.Home)
	if err != nil {
		return r.fail(err)
	}
	defer s.Close()
	switch command {
	case "get":
		return r.get(s)
	case "tag":
		return r.tag(s)
	case "delete":
		return r.delete(s)
	}
	if stored, code := r.storePiped(s); stored {
		return code
	}
	return r.search(s)
}

func (r *run) fail(err error) int {
	fmt.Fprintln(r.Stderr, "nclip:", err)
	return failed
}

func (r *run) misuse(err error) int {
	fmt.Fprintln(r.Stderr, "nclip:", err)
	fmt.Fprintln(r.Stderr, "nclip --help shows how it works.")
	return misused
}

// storePiped stores what comes through a pipe, if this call is one of
// "command | nclip" or "command | nclip #tag …". Words that are not tags
// make it a search, and so does an empty pipe: programs that start nclip
// without a terminal hand it an empty input.
func (r *run) storePiped(s *store.Store) (stored bool, code int) {
	if !r.StdinPiped || r.o.literal {
		return false, 0
	}
	var tags []string
	for _, arg := range r.o.words {
		// Several tags in one quoted argument count each, as in a search.
		for _, w := range strings.Fields(arg) {
			tag, isTag := query.IsTag(w)
			if !isTag {
				return false, 0
			}
			tags = append(tags, tag)
		}
	}
	raw, err := r.readPipe()
	if err != nil {
		return true, r.fail(err)
	}
	if len(raw) == 0 {
		return false, 0
	}
	text := r.Decode(raw)
	// One line ending goes: echo and PowerShell add it, and pasting it into
	// a terminal would press Enter.
	if cut, found := strings.CutSuffix(text, "\r\n"); found {
		text = cut
	} else {
		text = strings.TrimSuffix(text, "\n")
	}
	if strings.TrimSpace(text) == "" {
		return true, r.fail(errors.New("nothing but blank space came through the pipe"))
	}
	e, err := s.Add(store.New{
		At: r.Now(), Kind: store.Classify(text, false), Copier: r.copier,
		App: "nclip", Title: r.ForegroundTitle(), Content: text, Tags: tags,
	})
	if err != nil {
		return true, r.fail(err)
	}
	r.list([]store.Entry{e})
	// A secret goes onto the clipboard as a password manager would put it:
	// kept out of Windows' clipboard history and other clipboard managers.
	if err := r.SetClipboard(text, e.Secret()); err != nil {
		return true, r.fail(fmt.Errorf("stored as %s, but it did not get onto the clipboard: %w", store.Number(e.ID), err))
	}
	return true, ok
}

// patience is how long nclip waits for a pipe in silence.
var patience = 2 * time.Second

// readPipe reads what comes through the pipe. A pipe that stays open and
// silent can't be told from a slow command, so nclip keeps waiting, but says
// what it is waiting for: programs that start nclip for someone, as AI tools
// do, often leave it an input that never ends.
func (r *run) readPipe() ([]byte, error) {
	done, told := make(chan struct{}), make(chan struct{})
	defer func() { close(done); <-told }()
	first := make(chan struct{})
	go func() {
		defer close(told)
		select {
		case <-first:
		case <-done:
		case <-time.After(patience):
			fmt.Fprintln(r.Stderr, "nclip: waiting for input to store. To list or search instead, give it none: add < NUL in cmd, < /dev/null in bash and zsh, or start with $null | in PowerShell.")
		}
	}()
	var raw []byte
	heard := false
	buf := make([]byte, 64<<10)
	for {
		n, err := r.Stdin.Read(buf)
		if !heard && (n > 0 || err != nil) {
			close(first)
			heard = true
		}
		raw = append(raw, buf[:n]...)
		if err == io.EOF {
			return raw, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (r *run) search(s *store.Store) int {
	q, err := query.Parse(r.o.words, r.Now())
	if err != nil {
		return r.misuse(err)
	}
	found, err := s.Find(store.Filter{Query: q, HideSecret: r.ai, HideUnread: r.ai, Limit: r.o.limit})
	if err != nil {
		return r.fail(err)
	}
	if len(found) == 0 && !q.Empty() {
		fmt.Fprintln(r.Stderr, "nclip: nothing found")
		return failed
	}
	r.list(found)
	return ok
}

// entry reads an entry number as get, tag and delete take it: hex digits,
// with or without 0x, or "last" for the newest (the newest picture with
// --image or --text). An AI gets no secret entry, and a picture only once
// it was read; see settled.
func (r *run) entry(s *store.Store, word string) (store.Entry, error) {
	if word == "last" {
		f := store.Filter{HideSecret: r.ai, Limit: 1}
		if r.o.image || r.o.text {
			f.Kind = store.Picture
		}
		for {
			found, err := s.Find(f)
			if err != nil {
				return store.Entry{}, err
			}
			if len(found) == 0 {
				if r.o.image || r.o.text {
					return store.Entry{}, errors.New("there is no picture in the history")
				}
				return store.Entry{}, errors.New("the history is empty")
			}
			e, err := r.settled(s, found[0])
			if err != nil || !r.ai || !e.Secret() {
				return e, err
			}
			// Read just now, it turned out to be a secret: for an AI it is
			// not there, and the newest is the one before it.
		}
	}
	digits := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(word, `\`), "0x"), "0X")
	id, err := strconv.ParseInt(digits, 16, 64)
	if err != nil || id < 1 {
		return store.Entry{}, fmt.Errorf("%q is not an entry number; numbers look like a3f2", word)
	}
	e, err := s.Get(id)
	if errors.Is(err, store.ErrNotFound) {
		return store.Entry{}, fmt.Errorf("there is no entry %s", store.Number(id))
	}
	if err != nil {
		return store.Entry{}, err
	}
	if e, err = r.settled(s, e); err != nil {
		return store.Entry{}, err
	}
	if r.ai && e.Secret() {
		return store.Entry{}, fmt.Errorf("entry %s is secret", store.Number(id))
	}
	if r.o.image && e.Kind != store.Picture {
		return store.Entry{}, fmt.Errorf("entry %s is not a picture", store.Number(id))
	}
	return e, nil
}

// settled is an entry as an AI may be asked about it. What is written in a
// picture can make it a secret, and nobody knows before it was read. So a
// picture the watcher has not looked at yet is read first, here and now, and
// its text stored. One that can't be read is not given to an AI: not the
// picture, not its line, and it can't be tagged or deleted by one.
func (r *run) settled(s *store.Store, e store.Entry) (store.Entry, error) {
	if !r.ai || e.Kind != store.Picture || e.Read || e.Secret() {
		return e, nil
	}
	read, err := app.ReadPicture(s, e, r.ReadText)
	if err != nil && !errors.Is(err, app.ErrNoReader) {
		return store.Entry{}, fmt.Errorf("entry %s is a picture that could not be read, and a picture is not for AIs until it was: %w", store.Number(e.ID), err)
	}
	return read, nil
}

func (r *run) get(s *store.Store) int {
	if len(r.o.words) != 2 {
		return r.misuse(errors.New("get takes one entry number, or last"))
	}
	if r.o.image && r.o.text {
		return r.misuse(errors.New("get gives a picture with --image or what is written in it with --text, not both"))
	}
	e, err := r.entry(s, r.o.words[1])
	if err != nil {
		return r.fail(err)
	}
	if e.Kind == store.Picture && r.o.text {
		return r.written(s, e)
	}
	if e.Kind == store.Picture {
		// A picture can't be shown as four characters and two: a secret one
		// is given whole or not at all.
		if e.Secret() && !r.o.reveal {
			return r.fail(fmt.Errorf("entry %s is a secret picture; get --reveal gives it", store.Number(e.ID)))
		}
		file := s.Path(e)
		switch {
		case r.o.out != "":
			raw, err := os.ReadFile(file)
			if err == nil {
				err = os.WriteFile(r.o.out, raw, 0o644)
			}
			if err != nil {
				return r.fail(err)
			}
		case r.OutTerminal:
			// A terminal can't show a picture; say where it is.
			fmt.Fprintln(r.Stdout, file)
		default:
			raw, err := os.ReadFile(file)
			if err != nil {
				return r.fail(err)
			}
			r.Stdout.Write(raw)
		}
		return ok
	}
	text := e.Content
	if e.Secret() && !r.o.reveal {
		text = secret.Mask(text)
	}
	return r.print(text)
}

// print gives a text out: into the file -o names, or as it is.
func (r *run) print(text string) int {
	if r.o.out != "" {
		if err := os.WriteFile(r.o.out, []byte(text), 0o644); err != nil {
			return r.fail(err)
		}
		return ok
	}
	if r.OutTerminal && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	io.WriteString(r.Stdout, text)
	return ok
}

// written is get --text for a picture: what is written in it, and nothing
// for a picture without text. A picture the watcher has not looked at yet is
// read now, and its text stored, before anything of it is given out: what
// is read can be a secret, and then an AI gets none of it, and a person the
// first four and last two characters unless --reveal asks for all.
func (r *run) written(s *store.Store, e store.Entry) int {
	if !e.Read {
		read, err := app.ReadPicture(s, e, r.ReadText)
		switch {
		case errors.Is(err, app.ErrNoReader):
			fmt.Fprintln(r.Stderr, "nclip:", err)
		case err != nil:
			return r.fail(fmt.Errorf("entry %s was not read: %w", store.Number(e.ID), err))
		}
		e = read
	}
	text := e.Text
	switch {
	case e.Secret() && r.ai:
		return r.fail(fmt.Errorf("entry %s is secret", store.Number(e.ID)))
	case e.Secret() && !r.o.reveal && text != "":
		text = secret.Mask(text)
	}
	return r.print(text)
}

func (r *run) tag(s *store.Store) int {
	if len(r.o.words) < 3 {
		return r.misuse(errors.New(`tag takes an entry number and tags: nclip tag a3f2 \#invoice`))
	}
	e, err := r.entry(s, r.o.words[1])
	if err != nil {
		return r.fail(err)
	}
	var tags []string
	for _, w := range r.o.words[2:] {
		tags = append(tags, strings.TrimPrefix(w, `\`))
	}
	if e, err = s.Tag(e.ID, tags); err != nil {
		return r.fail(err)
	}
	long := r.o.long
	r.o.long = true // show the tags it has now
	r.list([]store.Entry{e})
	r.o.long = long
	return ok
}

func (r *run) delete(s *store.Store) int {
	if len(r.o.words) < 2 {
		return r.misuse(errors.New("delete takes entry numbers: nclip delete a3f2"))
	}
	code := ok
	for _, w := range r.o.words[1:] {
		e, err := r.entry(s, w)
		if err == nil {
			err = s.Delete(e.ID)
		}
		if err != nil {
			code = r.fail(err)
			continue
		}
		fmt.Fprintln(r.Stdout, "deleted", store.Number(e.ID))
	}
	return code
}

func (r *run) recovery() int {
	if r.ai {
		return r.fail(errors.New("the recovery words are not for AIs"))
	}
	if len(r.o.words) != 1 {
		return r.misuse(errors.New("recovery takes no words; --copy puts them on the clipboard"))
	}
	key, err := app.Key(r.Home)
	if errors.Is(err, os.ErrNotExist) {
		// No history yet: opening it makes the key.
		var s *store.Store
		if s, err = app.OpenStore(r.Home); err == nil {
			s.Close()
			key, err = app.Key(r.Home)
		}
	}
	if err != nil {
		return r.fail(err)
	}
	words, err := bip39.Encode(key)
	if err != nil {
		return r.fail(err)
	}
	if r.o.copy {
		if err := r.SetClipboard(strings.Join(words, " "), true); err != nil {
			return r.fail(err)
		}
		fmt.Fprintln(r.Stdout, "The 24 recovery words are on the clipboard. They stay out of nclip's history and out of Windows' clipboard history.")
		return ok
	}
	for i := 0; i < len(words); i += 6 {
		fmt.Fprintln(r.Stdout, strings.Join(words[i:i+6], " "))
	}
	return ok
}

func (r *run) restore() int {
	if r.ai {
		return r.fail(errors.New("the recovery words are not for AIs"))
	}
	if len(r.o.words) != 1 {
		return r.misuse(errors.New("restore reads the words when it runs, so they don't end up in the shell's history: nclip restore"))
	}
	if !r.StdinPiped {
		fmt.Fprintln(r.Stderr, "The 24 recovery words, on one line or several, then Enter:")
	}
	var words []string
	lines := bufio.NewScanner(r.Stdin)
	for len(words) < 24 && lines.Scan() {
		line := strings.Fields(lines.Text())
		if len(line) == 0 && !r.StdinPiped && len(words) > 0 {
			break // an empty line at the terminal ends the input
		}
		words = append(words, line...)
	}
	key, err := bip39.Decode(words)
	if err != nil {
		return r.fail(err)
	}
	hasHistory, err := app.Restore(r.Home, key)
	if err != nil {
		return r.fail(err)
	}
	if hasHistory {
		fmt.Fprintln(r.Stdout, "The history in", r.Home, "opens again.")
	} else {
		fmt.Fprintln(r.Stdout, "The key is in place. There is no history in", r.Home, "yet: copy history.db and the images folder from your old computer there, or start a new history under the same words.")
	}
	r.StartWatcher()
	return ok
}

// Colours for a terminal; the list is plain everywhere else.
var kindColor = map[string]string{
	store.Picture: "35", store.Link: "34", store.File: "33", store.Secret: "31",
}

// list prints entries one line each: number, kind, date and time, and the
// start of the content. A text of three lines or more shows its line count.
func (r *run) list(entries []store.Entry) {
	kinds := make([]string, len(entries))
	pad := 0
	for i, e := range entries {
		kinds[i] = e.KindLabel()
		pad = max(pad, len(kinds[i]))
	}
	paint := func(code, text string) string {
		if !r.Color || code == "" {
			return text
		}
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}
	width := 120 // a pipe gets a fixed width
	if r.OutTerminal && r.Width > 0 {
		width = r.Width - 1
	}
	out := bufio.NewWriter(r.Stdout)
	defer out.Flush()
	for i, e := range entries {
		number, when := store.Number(e.ID), e.At.Local().Format("2006-01-02 15:04")
		room := width - len(number) - 2 - pad - 2 - len(when) - 2
		fmt.Fprintf(out, "%s  %s%s  %s  %s\n", paint("2", number), paint(kindColor[e.Kind], kinds[i]),
			strings.Repeat(" ", pad-len(kinds[i])), paint("2", when), fit(r.summary(e), room))
		if r.o.long {
			detail := "@" + e.Copier
			for _, t := range e.Tags {
				detail += " #" + t
			}
			if e.Title != "" {
				detail += " · " + e.Title
			}
			fmt.Fprintf(out, "%s%s\n", strings.Repeat(" ", len(number)+2), paint("2", fit(detail, width-len(number)-2)))
		}
	}
}

// summary is the start of an entry on one line, a secret masked.
func (r *run) summary(e store.Entry) string {
	switch {
	case e.Kind == store.Picture || !e.Secret():
		return e.Summary()
	case r.ai:
		return "(hidden from AIs)"
	}
	return secret.Mask(e.Content)
}

// fit cuts a line to a width, counted in characters.
func fit(line string, width int) string {
	if width < 8 {
		width = 8
	}
	r := []rune(line)
	if len(r) <= width {
		return line
	}
	return string(r[:width-1]) + "…"
}

// WatcherBeside is where nclipd is if it is installed with nclip.
func WatcherBeside() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	path := filepath.Join(filepath.Dir(exe), "nclipd.exe")
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}
