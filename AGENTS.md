# AGENTS.md

Notes for anyone, human or AI, who changes this repository.

**To use nclip as an AI** (read the user's clipboard history, search it, put text into it), read [docs/ai/nclip/SKILL.md](docs/ai/nclip/SKILL.md). In short: set `NCLIP_AS` to your name; "look at nclip 3f" is `nclip 0x3f`; "what did I copy last?" is `nclip -l`; "search nclip for invoice" is `nclip invoice`; pipe things in with your tags; `#secret` entries are not yours to read.

## What this is

A clipboard history for Windows in two programs. `nclipd.exe` records every copy; it has an icon in the tray and the popup that a hotkey brings up to search and paste. `nclip.exe` is the command line that lists, searches, prints, tags and stores. Both open the same encrypted history in `%LOCALAPPDATA%\nclip`. README.md describes what they do for the user.

## Ground rules

- **Every copy is its own entry.** Nothing is merged or skipped as a duplicate. nclipd skips only what nclip itself put on the clipboard, which carries the clipboard format `nclip`. The same content put on the clipboard again within a second is a program writing its copy twice, and is recorded once; the second counts from when nclipd was done with the first, which for a large picture on a busy computer is later than when it arrived.
- **Numbers are never reused.** A deleted entry leaves a gap.
- **Secrets stay from AIs.** A caller with `NCLIP_AS` or `--as` gets no `#secret` entry: not in a list, a search, by its number, with `-l`, `-b`, `get`, `tag`, `untag` or `delete`, with no option. The text read from a picture is content like any other: it goes through the same detection, so a picture with a secret written in it is `#secret`, and its text is masked and withheld like the picture. Until a picture was read nobody knows whether it is one, so an AI gets no unread picture either: none in a list or a search, and one asked for by number, with `-l` or as `last` is read first, and not given if that fails; with `-l 3`, the pictures on the way down to the third are read too. A failed reading is not a reading: the picture stays unread and is tried again. Where Windows has no recognition language at all, no picture is read, so every picture stays unread and from AIs until Windows has one; nothing counts a picture as read that nobody read. A new command or output has to keep that; `TestSecretsForPeopleAndAIs` is where it is checked.
- **Content is written to one place, the encrypted history.** The text read from pictures included. Not to nclipd.log, not to an error message, not to a temp file. Pictures are the one exception, by design: plain PNG files under `images\`.
- **Files are never copied**, only their paths.
- **A text keeps two more forms, and no others.** The **HTML Format** and the **Rich Text Format** a copy offers are kept beside its plain text, in the same encrypted entry, as the copying program wrote them, and Enter gives all three back. No Excel formats, no OLE objects, no list of formats to choose from. The list, the search and the command line go by the plain text; Shift+Enter pastes the plain text alone.
- **A text over 1 MB is not recorded**, copied or piped. The watcher reads no more of a text than that, asks for the HTML and RTF only once the text is in and within the limit (a program like Excel makes them when asked, and that can take it seconds), and leaves out a form that is over 8 MB. nclipd.log gets one line, without the content. Pictures have no limit.
- **`nclip` alone prints the clips and nothing else.** One line per entry, how it starts: no number, no type, no date. Those are `-v`, and the second line is `-vv`. What prints one entry whole (`-l`, a lone `0x` number, `get`) gives a picture to a terminal as the text in it and to a file or a pipe as the PNG; `-b` gives the bytes as they are, and never to a terminal.
- **nclip never brings up the recovery words by itself.** Only `--help` and the message of a locked history mention them.
- **A history without its key stays locked.** No new key is made over an existing history.
- **The grammar is a subset of Neo's.** `docs/grammar.md` is the written form and `docs/grammar-examples.json` the contract; a change to the grammar changes both, and nothing is added that Neo reads differently.
- **In the popup, lower case is the search and capitals are commands.** A new command takes Shift and a letter, never a plain key, and nothing puts a capital into the search field. The popup is used with the keyboard alone; the mouse may work and is never needed.
- **The keys are the popup's, also while the preview's window is up.** Windows gives the keyboard to a window that is made, clicked or moved; the preview's gives it back at once, and the popup goes away only when neither of nclip's windows is in front. A change to the preview is checked on that, with the preview over the popup and beside it, and on screens with different scaling.
- **A paste goes by the history, not by the list.** The popup's list is as old as its last search. What Enter and Shift+Enter put on the clipboard, and whether it is kept out of other clipboard histories, is decided on the entry as the history has it at that moment; a picture that was not read yet goes as a secret does.
- **The popup opens with the keyboard in the search field, and Enter pastes into the window it was called from.** Every change to the popup is checked on these two first, on a watcher that was just started too: its first popup is made differently from the later ones. If that window can't be brought back to the front, nothing is typed anywhere.
- **`#type:`, `#app:` and `#format:` are nclip's own tags.** Nobody else sets them. `#type:` and `#app:` never come off; every other tag can be taken off, `#secret` and a `#format:` included, with `nclip untag` or by deleting it from the line Shift+T opens. That line shows the entry's tags as the history has them when it opens, and Enter saves what was changed in it and nothing else: a tag the entry got meanwhile, a `#secret` from a picture just read, stays. A `#format:` tag is set only for a text that is surely that format: a missed tag costs nothing, a wrong one is noise.
- **Copying is never slowed down.** Pictures are read in a run of their own, `nclipd --read`, which the watcher starts at idle priority after a picture is stored; one picture at a time, the newest first.
- **Real dates and times everywhere**, as `2026-12-02 18:21`. No "2h ago".
- **No settings window and no notifications**, but one: where Windows has no language to read pictures in, nclipd says once, ever, that pictures stay private until it has. `state.json` remembers that it was said.
- **Static programs.** `CGO_ENABLED=0`; SQLite is github.com/ncruces/go-sqlite3, which needs no C compiler.
- **Simple over clever.** No new dependency, package or abstraction without a need the current code cannot meet.

## Layout

| Path | What it holds |
| --- | --- |
| `cmd/nclip`, `cmd/nclipd` | the two programs; a few lines each that wire the packages together. `nclipd --read` is the run that reads the text in pictures |
| `internal/cli` | the nclip command: options, list, search, one entry whole, pipe, tag, untag, delete, recovery, restore |
| `internal/popup` | what the popup knows and does, without a window: search, selection, views, personas, preview and where its window goes, details, tagging, revealing |
| `internal/ui` | the popup drawn with Gio, and its keys; it knows no window either, so its tests send keys on any system |
| `internal/store` | the history: schema, encryption, full-text index, picture files, the text read from them, a text's HTML and RTF, tags, format tags, the sweep |
| `internal/query` | the search grammar |
| `internal/secret` | what counts as a secret, and how one is masked |
| `internal/bip39` | the key as 24 words and back |
| `internal/app` | the history's folder, config.json, state.json, the key with DPAPI |
| `internal/platform` | everything Windows: clipboard, hotkey, tray icon, placing the popup and the preview, pasting, reading text in pictures (Windows.Media.Ocr, called without cgo), DPAPI, console; stubs for other systems so the tests run anywhere |
| `internal/fixture`, `tools/fixture` | a made-up history of any size, for speed checks |
| `tools/shots` | draws the popup's views into PNG files without a window, to look at a layout change |
| `docs/` | the grammar and its examples; the skill for AIs |
| `build`, `install.cmd`, `install.ps1` | cross-build from any system; build and install on Windows |

## Build and test

```sh
./build          # builds/nclip.exe and builds/nclipd.exe, version stamped
go vet ./... && GOOS=windows go vet ./...
go test ./...
```

The tests run on Linux and Windows and touch no clipboard and no real history. The popup's tests send it keys without a window. What only Windows can show (the watcher, the hotkey, the tray, the popup and its preview on a real desktop, pasting, reading text in pictures, DPAPI, the console) has to be tried there, on a computer nobody is working at: the popup takes the keyboard and pasting sets the clipboard. Do that on a history of its own, never on the user's:

```
set NCLIP_HOME=C:\Temp\nclip-try
builds\nclipd.exe
builds\nclip.exe
```

`GOOS=windows go test -c -tags live -o builds/platform-live.test.exe ./internal/platform` builds the one test that pastes for real: into two windows of its own. It keeps everything the clipboard holds first, in memory, and puts it back afterwards; if something there can't be kept, it does not start. Run it on such a computer too, as `platform-live.test.exe -test.run TestLivePaste -test.v`. `TestLiveKeep` in the same program keeps the clipboard that way while you try something else there: it makes the file `NCLIP_KEEP` names once everything is kept, and puts it all back when that file is removed. `TestLiveNotify` shows nclipd's one notification from a tray icon of its own, for someone to look at.

`NCLIP_HOME` moves the whole history, key included. A watcher started this way runs beside the installed one, with a tray icon of its own; stop it when you are done (Quit in its tray menu). Only one program can have a hotkey: the watcher that starts second writes into its `nclipd.log` that the hotkey is taken, and opens its popup from its tray icon only. `go run ./tools/fixture 10000` fills an empty `NCLIP_HOME` with ten thousand entries.

The clipboard is the user's. A test that copies keeps what was there first, all of it and not only its text, does not copy if it can't, and puts it back.

`go run -tags shots,novulkan ./tools/shots temp/shots` draws the popup's views, dark and light, into PNG files. It is the one thing here that needs cgo and a graphics driver (EGL on Linux), which is why it sits behind a build tag; the programs and the tests need neither. The fonts are not Windows' own, so the pictures show the layout, not the last pixel.

Gio (gioui.org) draws the popup. On Windows it needs no C compiler; only `cmd/nclipd` imports its window package, and only in its Windows file, so `go vet ./...` and the tests run on any system.

## Version

`VERSION` holds `MAJOR.MINOR` and is changed by hand. The third number is the count of commits since `VERSION` last changed, that commit being 1. `./build` and `install.ps1` work it out from git, so nothing else stores a version. For a copy of the source without its `.git` folder, both take the number and the commit from the environment: `BUILD_N=7 BUILD_HASH=3bc09b7`. `nclip --version` shows `0.1.7 (3bc09b7)`, or `0.1.7+dev (3bc09b7)` when built with uncommitted changes.

## Git

- Work on `main`. No feature branches.
- Leave the working tree clean. Say what you left uncommitted, and why.
- GitHub refuses a push that contains something shaped like a real token. Test data for the secret detection is therefore written in two halves (`"ghp_" + "…"`); keep it that way.

## Housekeeping

- `builds/` is build output and `temp/` is scratch. Both are ignored by git; never commit from them.
- Things worth keeping for a while (screenshots, terminal output) go into `temp/`, not the system's temp folder.
- Before you finish, remove the scratch you made, test histories and test watchers on Windows included. Leave files someone else put there, and name them in your report.
- No task lists, status notes or review records in the repository. It holds code, build scripts and documentation of the program as it is now. Comments describe behaviour, not tickets.
