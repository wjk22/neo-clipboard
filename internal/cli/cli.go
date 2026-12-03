// Package cli is the nclip command: list, search, print an entry whole,
// store from a pipe, tag, untag, delete, the trash, the config file and the
// recovery words.
package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
	Edit            func(path string) error          // open a text file for the user to edit
}

const usage = `nclip finds what you copied.

  nclip                       what you copied, newest first, one line each
  nclip <query>               search
  nclip -l                    the newest entry, whole; -l 2 is the one before
                              it, -l invoice the newest that matches
  nclip 0x2a                  entry 0002a, whole
  <command> | nclip [#tag …]  store what comes through the pipe, with these
                              tags, and put it on the clipboard
  nclip get <number>          an entry, whole; "last" is the newest
  nclip tag <number> #tag …   add tags to an entry
  nclip untag <number> #tag … take tags off an entry; #secret comes off too,
                              #app: and #type: stay
  nclip delete <number> …     delete entries for good
  nclip --trash               what is in the trash, where Del in the popup
                              moves an entry; --trash with a query, a number
                              or a command looks there instead of the history
  nclip -gc                   empty the trash: delete what is in it for good,
                              picture files too; -gc 7 only what has been
                              there for more than 7 days
  nclip config                open config.json, the settings as a file:
                              personas, hotkey, apps to ignore, days to keep
  nclip recovery              show the 24 recovery words of the history's key
  nclip recovery > words.txt  save them to a file (in Windows PowerShell 5:
                              nclip recovery -o words.txt). The file is the
                              key in plain text: store it safely, delete it
  nclip recovery --copy       put them on the clipboard instead, kept out of
                              clipboard histories
  nclip restore < words.txt   open the history on a new computer or under
                              another login with the 24 recovery words, from the file
                              (in PowerShell: nclip restore -i words.txt)
  nclip restore               the same, and it asks for the words

A query is made of
  words        each starts a word in the content, in what is written in a
               picture, in the window title or in a tag
  #tag         #invoice   #app:firefox   #type:picture   #format:json   #secret
  @copier      @wojtek finds wojtek and every wojtek-… persona; @kowalski
  @!date       @!today  @!yesterday  @!now-7d  @!now-2h  @!2026-12-02  @!2026-11
  0xnumber     0xa3f2 is entry 0a3f2
  /type        /t text  /p pictures  /l links  /f files  /s secrets, each
               short for its tag: /p is #type:picture
and every part must hold: nclip /l github \@!today. Shells have their own
use for # @ and !, so write a backslash in front: nclip \#invoice \@!now-7d.
In zsh and bash the ! needs one too: \@\!now-7d. All of it works the same in
cmd and PowerShell. (Git Bash makes a path of /p; write //p there.)

An entry printed whole is a text as it is. A picture is what is written in
it when it goes to the terminal, and the PNG when it goes into a file or a
pipe: nclip 0x2d > picture.png.

Options
  -n <count>     how many entries to show (20)
  -v             each entry with its number, type, date and time
  -vv            and a second line: who copied it, its tags, its window
  -l             print one entry whole: the newest, or the newest found
  -b             an entry's bytes as they are, for a file or a pipe:
                 nclip -b 0x2d > picture.png, nclip -l -b > shot.png
  -o <file>      write the entry to a file instead of printing it
  -i <file>      restore: read the recovery words from this file
  --trash        the trash instead of the history (also /trash)
  --text         of a picture, what is written in it, into a pipe too
  --image        of a picture, the picture; with -l or last the newest one
  --reveal       show a secret in full instead of masked, as abc********yz;
                 a secret picture needs it
  --as <name>    say who you are for this call; AIs set NCLIP_AS instead
  --             everything after it is a search word: nclip -- get
  --version, --help (also -h and /?)

The history is in {home}: history.db (encrypted) and images.

nclipd records what you copy. It has an icon in the tray, and Ctrl+` + "`" + ` in any
program brings up its popup: type to search, Enter pastes, /? shows its keys.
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
	verbose int  // 1 for -v, 2 for -vv
	last    bool // -l: one entry whole, the newest
	bytes   bool // -b: its bytes as they are
	out     string
	in      string // -i: the file restore reads the words from
	trash   bool   // --trash: the trash instead of the history
	gc      bool   // -gc: empty the trash
	gcDays  int    // of what has been in it for more than so many days; 0 for all of it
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
		case name == "-i":
			o.in, err = value(&i, "-i")
		case arg == "--trash" || arg == "/trash":
			o.trash = true
		case name == "-gc":
			// The days are the option's if a number follows: nclip -gc 7.
			o.gc = true
			days := ""
			if strings.Contains(arg, "=") {
				days, err = value(&i, "-gc")
			} else if i+1 < len(args) && args[i+1] != "" && strings.Trim(args[i+1], "0123456789") == "" {
				i++
				days = args[i]
			}
			if days != "" {
				if o.gcDays, err = strconv.Atoi(days); err != nil {
					err = fmt.Errorf("-gc takes a number of days, not %q", days)
				}
			}
		case arg == "-l":
			o.last = true
		case arg == "-b":
			o.bytes = true
		case arg == "-v":
			o.verbose++
		case arg == "-vv":
			o.verbose += 2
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
		fmt.Fprint(r.Stdout, strings.Replace(usage, "{home}", r.Home, 1))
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
	case "config":
		return r.config()
	}
	if r.o.in != "" {
		return r.misuse(errors.New("-i names the file restore reads the recovery words from: nclip restore -i words.txt"))
	}
	if r.ai && (r.o.trash || r.o.gc) {
		// For an AI there is no trash: what is in it does not exist.
		return r.fail(errors.New("the trash is not for AIs"))
	}
	s, err := app.OpenStore(r.Home)
	if err != nil {
		return r.fail(err)
	}
	defer s.Close()
	if r.o.gc {
		return r.empty(s)
	}
	switch command {
	case "get":
		return r.get(s)
	case "tag", "untag":
		return r.tag(s, command == "untag")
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
	// -l and -b ask for an entry and --trash looks into the trash: such a
	// call never stores, and never waits.
	if !r.StdinPiped || r.o.literal || r.o.last || r.o.bytes || r.o.trash {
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
	if len(text) > store.MaxText {
		return true, r.fail(fmt.Errorf("nothing was stored: %w", store.ErrTooLong))
	}
	e, err := s.Add(store.New{
		At: r.Now(), Kind: store.Classify(text, false), Copier: r.copier,
		App: "nclip", Title: r.ForegroundTitle(), Content: text, Tags: tags,
	})
	if err != nil {
		return true, r.fail(err)
	}
	r.list([]store.Entry{e}, max(1, r.o.verbose)) // with the number it got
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

// search lists what a query finds. Two calls give one entry whole instead:
// with -l the newest that is found, and a query that is one entry number
// and nothing else, as in nclip 0x2a, that entry.
func (r *run) search(s *store.Store) int {
	words, nth := r.o.words, 1
	if r.o.last && !r.o.literal && len(words) > 0 {
		// -l 2 is the one before the newest. To search for a number
		// instead: nclip -l -- 2.
		if n, err := strconv.Atoi(words[0]); err == nil && n >= 1 {
			words, nth = words[1:], n
		}
	}
	q, err := query.Parse(query.Expand(words), r.Now())
	if err != nil {
		return r.misuse(err)
	}
	if r.o.image && r.o.text {
		return r.misuse(errors.New("a picture comes as the picture with --image or as what is written in it with --text, not both"))
	}
	switch {
	case r.o.last:
		e, err := r.newest(s, q, nth)
		if err != nil {
			return r.fail(err)
		}
		return r.whole(s, e)
	case len(q.Numbers) == 1 && len(q.Words)+len(q.Tags)+len(q.Copiers)+len(q.Spans) == 0:
		e, err := r.entry(s, strconv.FormatInt(q.Numbers[0], 16))
		if err != nil {
			return r.fail(err)
		}
		return r.whole(s, e)
	case r.o.bytes:
		return r.misuse(errors.New("-b gives one entry; say which: nclip -b 0x2d, or nclip -l -b for the newest"))
	}
	found, err := s.Find(store.Filter{Query: q, HideSecret: r.ai, HideUnread: r.ai, Trash: r.o.trash, Limit: r.o.limit})
	if err != nil {
		return r.fail(err)
	}
	if len(found) == 0 && !q.Empty() {
		fmt.Fprintln(r.Stderr, "nclip: nothing found")
		return failed
	}
	r.list(found, r.o.verbose)
	return ok
}

// newest is the newest entry a query finds, or with nth the one that many
// from the top: 2 is the one before the newest. With --image or --text it
// is the newest picture. An AI gets no secret, and a picture only once it
// was read, so the pictures on the way down to the one asked for are read
// first; see settled.
func (r *run) newest(s *store.Store, q query.Query, nth int) (store.Entry, error) {
	f := store.Filter{Query: q, HideSecret: r.ai, Trash: r.o.trash, Limit: nth}
	if r.o.image || r.o.text {
		f.Kind = store.Picture
	}
	for {
		found, err := s.Find(f)
		if err != nil {
			return store.Entry{}, err
		}
		switch {
		case len(found) >= nth:
		case !q.Empty() || nth > 1:
			return store.Entry{}, errors.New("nothing found")
		case f.Kind == store.Picture && f.Trash:
			return store.Entry{}, errors.New("there is no picture in the trash")
		case f.Kind == store.Picture:
			return store.Entry{}, errors.New("there is no picture in the history")
		case f.Trash:
			return store.Entry{}, errors.New("the trash is empty")
		default:
			return store.Entry{}, errors.New("the history is empty")
		}
		turned := false
		for i := range found {
			if found[i], err = r.settled(s, found[i]); err != nil {
				return store.Entry{}, err
			}
			turned = turned || r.ai && found[i].Secret()
		}
		if !turned {
			return found[nth-1], nil
		}
		// Read just now, one of them turned out to be a secret: for an AI
		// it is not there, and the count starts over without it.
	}
}

// entry reads an entry number as get, tag and delete take it: hex digits,
// with or without 0x, or "last" for the newest (the newest picture with
// --image or --text). An AI gets no secret entry, and a picture only once
// it was read; see settled. An entry in the trash is given with --trash
// only, and to an AI it is not there.
func (r *run) entry(s *store.Store, word string) (store.Entry, error) {
	if word == "last" {
		return r.newest(s, query.Query{}, 1)
	}
	digits := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(word, `\`), "0x"), "0X")
	id, err := strconv.ParseInt(digits, 16, 64)
	if err != nil || id < 1 {
		return store.Entry{}, fmt.Errorf("%q is not an entry number; numbers look like a3f2", word)
	}
	e, err := s.Get(id)
	if errors.Is(err, store.ErrNotFound) || err == nil && e.Trashed && r.ai {
		return store.Entry{}, fmt.Errorf("there is no entry %s", store.Number(id))
	}
	if err != nil {
		return store.Entry{}, err
	}
	switch {
	case e.Trashed && !r.o.trash:
		return store.Entry{}, fmt.Errorf("entry %s is in the trash; with --trash it is found there, and Shift+R in the popup's trash (/trash) restores it", store.Number(id))
	case !e.Trashed && r.o.trash:
		return store.Entry{}, fmt.Errorf("entry %s is not in the trash", store.Number(id))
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
	if err != nil {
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
	return r.whole(s, e)
}

// whole prints one entry whole. A text is printed as it is, a secret as
// its mask unless --reveal asks for it. A picture depends on where it goes:
// into a file or a pipe it is the PNG, and on a terminal, which can't show
// one, what is written in it, or its line of the list if nothing is.
func (r *run) whole(s *store.Store, e store.Entry) int {
	switch {
	case r.o.bytes:
		return r.original(s, e)
	case e.Kind != store.Picture:
		text := e.Content
		if e.Secret() && !r.o.reveal {
			text = secret.Mask(text)
		}
		return r.print(text)
	case r.o.text:
		return r.written(s, e, false)
	case r.OutTerminal && r.o.out == "" && !r.o.image:
		return r.written(s, e, true)
	case e.Secret() && !r.o.reveal:
		// A picture can't be shown as stars: a secret one is given whole or
		// not at all.
		return r.fail(fmt.Errorf("entry %s is a secret picture; --reveal gives it", store.Number(e.ID)))
	case r.OutTerminal && r.o.out == "":
		// --image at a terminal, which can't show one: say where it is.
		fmt.Fprintln(r.Stdout, s.Path(e))
		return ok
	}
	raw, err := os.ReadFile(s.Path(e))
	if err != nil {
		return r.fail(err)
	}
	return r.write(raw)
}

// original is -b: the entry's bytes as they are, a text's or a picture's
// file's, with nothing added, masked or left out. They go into a file or a
// pipe; a terminal gets one line that says so, and nothing else.
func (r *run) original(s *store.Store, e store.Entry) int {
	switch {
	case r.o.text || r.o.image:
		return r.misuse(errors.New("-b gives the entry as it is; leave out --text and --image"))
	case r.OutTerminal && r.o.out == "":
		return r.fail(fmt.Errorf("-b gives entry %s as bytes, for a file: add > file, or -o file", store.Number(e.ID)))
	case e.Secret() && !r.o.reveal:
		return r.fail(fmt.Errorf("entry %s is secret; --reveal gives it", store.Number(e.ID)))
	case e.Kind != store.Picture:
		return r.write([]byte(e.Content))
	}
	raw, err := os.ReadFile(s.Path(e))
	if err != nil {
		return r.fail(err)
	}
	return r.write(raw)
}

// write gives bytes out as they are: into the file -o names, or to the output.
func (r *run) write(raw []byte) int {
	if r.o.out != "" {
		if err := os.WriteFile(r.o.out, raw, 0o644); err != nil {
			return r.fail(err)
		}
		return ok
	}
	if _, err := r.Stdout.Write(raw); err != nil {
		return r.fail(err)
	}
	return ok
}

// print gives a text out: into the file -o names, or to the output, where a
// terminal gets a line end after it.
func (r *run) print(text string) int {
	if r.o.out == "" && r.OutTerminal && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return r.write([]byte(text))
}

// written prints what is written in a picture, and nothing for a picture
// without text; shown, as a terminal is given a picture, such a picture's
// line of the list instead, and it stays a line when the picture can't be
// read just now. A picture the watcher has not looked at yet is read now,
// and its text stored, before anything of it is given out: what is read can
// be a secret, and then an AI gets none of it, and a person its mask
// unless --reveal asks for it.
func (r *run) written(s *store.Store, e store.Entry, shown bool) int {
	if !e.Read {
		read, err := app.ReadPicture(s, e, r.ReadText)
		if err != nil && !shown {
			return r.fail(fmt.Errorf("entry %s was not read: %w", store.Number(e.ID), err))
		}
		e = read
	}
	text := e.Text
	switch {
	case e.Secret() && r.ai:
		return r.fail(fmt.Errorf("entry %s is secret", store.Number(e.ID)))
	case shown && text == "":
		r.list([]store.Entry{e}, r.o.verbose)
		return ok
	case e.Secret() && !r.o.reveal && text != "":
		text = secret.Mask(text)
	}
	return r.print(text)
}

// tag is nclip tag and, with off, nclip untag.
func (r *run) tag(s *store.Store, off bool) int {
	if len(r.o.words) < 3 {
		if off {
			return r.misuse(errors.New(`untag takes an entry number and tags: nclip untag a3f2 \#invoice`))
		}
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
	if off {
		e, err = s.Untag(e.ID, tags)
	} else {
		e, err = s.Tag(e.ID, tags)
	}
	if err != nil {
		return r.fail(err)
	}
	r.list([]store.Entry{e}, 2) // with the tags it has now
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

// empty is nclip -gc: what is in the trash is deleted for good, all of it
// or what has been there for more than a number of days.
func (r *run) empty(s *store.Store) int {
	if len(r.o.words) > 0 {
		return r.misuse(errors.New("-gc empties the trash and takes nothing but a number of days: nclip -gc 7"))
	}
	var before time.Time
	if r.o.gcDays > 0 {
		before = r.Now().AddDate(0, 0, -r.o.gcDays)
	}
	n, err := s.Empty(before)
	if err != nil {
		return r.fail(err)
	}
	what := "entries"
	if n == 1 {
		what = "entry"
	}
	switch {
	case n > 0:
		fmt.Fprintf(r.Stdout, "deleted %d %s from the trash\n", n, what)
	case r.o.gcDays > 0:
		fmt.Fprintf(r.Stdout, "nothing has been in the trash for more than %d days\n", r.o.gcDays)
	default:
		fmt.Fprintln(r.Stdout, "the trash is empty")
	}
	return ok
}

// config is nclip config: it says where config.json is, and opens it for a
// person to edit. An AI is told where it is.
func (r *run) config() int {
	if len(r.o.words) != 1 {
		return r.misuse(errors.New("config takes no words: it opens config.json"))
	}
	if err := app.WriteDefaultConfig(r.Home); err != nil {
		return r.fail(err)
	}
	file := app.ConfigFile(r.Home)
	fmt.Fprintln(r.Stdout, file)
	if r.ai || r.Edit == nil {
		return ok
	}
	if err := r.Edit(file); err != nil {
		return r.fail(fmt.Errorf("it did not open: %w", err))
	}
	return ok
}

func (r *run) recovery() int {
	if r.ai {
		return r.fail(errors.New("the recovery words are not for AIs"))
	}
	if len(r.o.words) != 1 {
		return r.misuse(errors.New("recovery takes no words; --copy puts them on the clipboard, -o writes them to a file"))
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
		fmt.Fprintln(r.Stdout, "The 24 recovery words are on the clipboard. They stay out of nclip's history and out of the system's clipboard history.")
		return ok
	}
	var lines strings.Builder
	for i := 0; i < len(words); i += 6 {
		fmt.Fprintln(&lines, strings.Join(words[i:i+6], " "))
	}
	if r.o.out != "" {
		// For the user alone: the file is the key.
		if err := os.WriteFile(r.o.out, []byte(lines.String()), 0o600); err != nil {
			return r.fail(err)
		}
		fmt.Fprintf(r.Stdout, "The 24 recovery words are in %s. That file is the history's key in plain text: put it where it is safe, then delete it.\n", r.o.out)
		return ok
	}
	fmt.Fprint(r.Stdout, lines.String())
	return ok
}

// recoveryWords reads the 24 words out of what a file or a pipe holds, as
// forgiving as it can be: the words are plain letters, so everything else
// only stands between them. That takes any mix of spaces and line ends,
// upper and lower case, a byte order mark, and UTF-16 as Windows PowerShell
// writes it with >, where every other byte is a zero.
func recoveryWords(raw []byte) []string {
	letters := make([]byte, 0, len(raw))
	for _, b := range raw {
		if b != 0 {
			letters = append(letters, b)
		}
	}
	return strings.FieldsFunc(strings.ToLower(string(letters)), func(c rune) bool { return c < 'a' || c > 'z' })
}

func (r *run) restore() int {
	if r.ai {
		return r.fail(errors.New("the recovery words are not for AIs"))
	}
	if len(r.o.words) != 1 {
		return r.misuse(errors.New("restore reads the words from a file or when it runs, so they don't end up in the shell's history: nclip restore < words.txt, nclip restore -i words.txt, or nclip restore"))
	}
	var words []string
	switch {
	case r.o.in != "":
		raw, err := os.ReadFile(r.o.in)
		if err != nil {
			return r.fail(err)
		}
		words = recoveryWords(raw)
	case r.StdinPiped:
		// The words and not much more: a file that is none is not read whole.
		raw, err := io.ReadAll(io.LimitReader(r.Stdin, 1<<20))
		if err != nil {
			return r.fail(err)
		}
		words = recoveryWords(raw)
	default:
		fmt.Fprintln(r.Stderr, "The 24 recovery words, on one line or several, then Enter:")
		lines := bufio.NewScanner(r.Stdin)
		for len(words) < 24 && lines.Scan() {
			line := recoveryWords(lines.Bytes())
			if len(line) == 0 && len(words) > 0 {
				break // an empty line at the terminal ends the input
			}
			words = append(words, line...)
		}
	}
	key, err := bip39.Decode(words)
	if err != nil {
		return r.fail(fmt.Errorf("%w; nothing was changed", err))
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

// list prints entries one line each: the start of the content, and nothing
// else, so the list reads as what was copied and a line can be searched and
// cut by other programs. On a terminal that reads colours, a line has the
// colour of its type. With verbose 1 the line begins with the number, the
// type, the date and the time; a text of three lines or more shows its line
// count, unless it is a secret. With verbose 2 a second line says who copied it, its tags and the
// window it came from.
func (r *run) list(entries []store.Entry, verbose int) {
	kinds := make([]string, len(entries))
	pad := 0
	for i, e := range entries {
		kinds[i] = e.KindLabel()
		if e.Secret() {
			kinds[i] = e.Kind // a list shows a secret masked: nothing tells its size
		}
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
		if verbose == 0 {
			fmt.Fprintln(out, paint(kindColor[e.Kind], fit(r.summary(e), width)))
			continue
		}
		number, when := store.Number(e.ID), e.At.Local().Format("2006-01-02 15:04")
		room := width - len(number) - 2 - pad - 2 - len(when) - 2
		fmt.Fprintf(out, "%s  %s%s  %s  %s\n", paint("2", number), paint(kindColor[e.Kind], kinds[i]),
			strings.Repeat(" ", pad-len(kinds[i])), paint("2", when), fit(r.summary(e), room))
		if verbose >= 2 {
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
	name := "nclipd"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(filepath.Dir(exe), name)
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}
