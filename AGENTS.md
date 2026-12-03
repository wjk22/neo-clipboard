# AGENTS.md

Notes for anyone, human or AI, who changes this repository.

**To use nclip as an AI** (read the user's clipboard history, search it, put text into it), read [docs/ai/nclip/SKILL.md](docs/ai/nclip/SKILL.md). In short: set `NCLIP_AS` to your name; "look at nclip 3f" is `nclip 0x3f`; "what did I copy last?" is `nclip -l`; "search nclip for invoice" is `nclip invoice`; pipe things in with your tags; `#secret` entries are not yours to read.

## What this is

A clipboard history in two programs, for Windows and for Linux with KDE Plasma 6 on Wayland. `nclipd` records every copy; it has an icon in the tray and the popup that a hotkey brings up to search and paste. `nclip` is the command line that lists, searches, prints, tags and stores. Both open the same encrypted history, in `%LOCALAPPDATA%\nclip` or in `~/.local/share/nclip`; its format is the same on both systems, and one made on either opens on the other with its recovery words. README.md is the front page and docs/manual.md the manual: between them, what the two do for the user.

## Ground rules

- **Every copy is its own entry.** Nothing is merged or skipped as a duplicate. nclipd skips only what nclip itself put on the clipboard, which carries the clipboard format `nclip`. The same content put on the clipboard again within a second is a program writing its copy twice, and is recorded once; the second counts from when nclipd was done with the first, which for a large picture on a busy computer is later than when it arrived.
- **Numbers are never reused.** A deleted entry leaves a gap.
- **Secrets stay from AIs.** A caller with `NCLIP_AS` or `--as` gets no `#secret` entry: not in a list, a search, by its number, with `-l`, `-b`, `get`, `tag`, `untag` or `delete`, with no option. The text read from a picture is content like any other: it goes through the same detection, so a picture with a secret written in it is `#secret`, and its text is masked and withheld like the picture. Until a picture was read nobody knows whether it is one, so an AI gets no unread picture either: none in a list or a search, and one asked for by number, with `-l` or as `last` is read first, and not given if that fails; with `-l 3`, the pictures on the way down to the third are read too. A failed reading is not a reading: the picture stays unread and is tried again. Where Windows has no recognition language at all, no picture is read, so every picture stays unread and from AIs until Windows has one; nothing counts a picture as read that nobody read. What is in the trash is not there for an AI either: in no list or search, not by its number, and `--trash` and `-gc` are refused. A new command or output has to keep that; `TestSecretsForPeopleAndAIs` is where it is checked.
- **A secret is shown as its first three characters, eight stars and its last two**, `s^2********3t`, wherever a person sees it hidden: the list, the details, the preview, a picture's text, the command line. The stars are eight whatever its length, and one of fewer than ten characters is the stars alone. Nothing beside it tells its size: no count of characters, lines or files in the details, and no line count behind its type. Shift+V shows the selected one in the popup, with its size, until the selection moves or the popup closes; `--reveal` prints one on the command line.
- **A link is a secret only for what it carries**: a name and password before the `@`, a token of a known format, or a parameter named like a secret. A word like "password" or "token" in an address makes none.
- **Content is written to one place, the encrypted history.** The text read from pictures included. Not to nclipd.log, not to an error message, not to a temp file. Pictures are the one exception, by design: plain PNG files under `images\`.
- **Files are never copied**, only their paths.
- **A text keeps two more forms, and no others.** The **HTML Format** and the **Rich Text Format** a copy offers are kept beside its plain text, in the same encrypted entry, as the copying program wrote them, and Enter gives all three back. No Excel formats, no OLE objects, no list of formats to choose from. The list, the search and the command line go by the plain text; Shift+Enter pastes the plain text alone.
- **A text over 1 MB is not recorded**, copied or piped. The watcher reads no more of a text than that, asks for the HTML and RTF only once the text is in and within the limit (a program like Excel makes them when asked, and that can take it seconds), and leaves out a form that is over 8 MB. nclipd.log gets one line, without the content. Pictures have no limit.
- **`nclip` alone prints the clips and nothing else.** One line per entry, how it starts: no number, no type, no date. Those are `-v`, and the second line is `-vv`. What prints one entry whole (`-l`, a lone `0x` number, `get`) gives a picture to a terminal as the text in it and to a file or a pipe as the PNG; `-b` gives the bytes as they are, and never to a terminal.
- **nclip never brings up the recovery words by itself.** Only `--help`, the message of a locked history and a row of the settings page mention them, and the page shows them when that row is asked to.
- **A history without its key stays locked.** No new key is made over an existing history.
- **The grammar is a subset of Neo's.** `docs/grammar.md` is the written form and `docs/grammar-examples.json` the contract; a change to the grammar changes both, and nothing is added that Neo reads differently. The words with a slash are nclip's own and no terms of it: `/t`, `/p`, `/l`, `/f` and `/s`, short for the `#type:` tags, are written out before a query is read, the same in the popup and on the command line, and `query.Parse` itself reads `/p` as the word it is in Neo.
- **In the popup, lower case is the search and capitals are commands.** A new command takes Shift and a letter, or a key that types nothing (the arrows to the sides, Del, Insert), never a key that types, and nothing puts a capital into the search field. Space is the one exception, and stays the only one: right behind a word of the search it is a space, anywhere else it marks. What a view needs beyond that is a word typed with a slash, as `/trash` and `/?`. The popup takes the same keys in every view, since which keys reach a window is settled a frame ahead; a line that takes tags or a setting gets the arrows and Del handed back. The popup is used with the keyboard alone; the mouse may work and is never needed.
- **Details and preview share one panel**, a window beside the popup, on the side that has more room. It swaps what it shows in place, without animation, and stays on that side while the popup is up. The room beside the popup is the largest it gets: a picture is made smaller to fit and a text wraps, so the list is always in view, and typing always searches. That is the one rule, without an exception for a small screen: beside a popup in the middle of one the panel is small, and it does not lie over the popup. One that was moved by hand keeps its place, wherever that is.
- **nclip's windows grow with a screen's scaling up to 125 %, and no further.** On a screen scaled to 150 % or more the popup and the panel are drawn and placed as at 125 %, and take less of it.
- **The keys are the popup's, also while the panel's window is up.** Windows gives the keyboard to a window that is made, clicked or moved; the panel's gives it back at once, and the popup goes away only when neither of nclip's windows is in front. A change to the panel is checked on that, with the panel beside the popup and, moved there by hand, over it, and on screens with different scaling.
- **A paste goes by the history, not by the list.** The popup's list is as old as its last search. What Enter and Shift+Enter put on the clipboard, and whether it is kept out of other clipboard histories, is decided on the entry as the history has it at that moment; a picture that was not read yet goes as a secret does. Marked entries are pasted in the order they were marked in, each as the history has it then; one that is gone meanwhile is left out.
- **The popup opens with the keyboard in the search field, and Enter pastes into the window it was called from.** Every change to the popup is checked on these two first, on a watcher that was just started too: its first popup is made differently from the later ones. If that window can't be brought back to the front, nothing is typed anywhere.
- **Del moves to the trash, and only a person empties it.** The trash is the hidden tag `#trash`: it is never shown, not on the entry, not among the tags, not in the tag line, and nobody sets or finds it by its name. `/trash` in the popup and `--trash` on the command line look into the trash, and `--trash` never stores what is piped in; Del there and `nclip -gc` delete for good, without asking. nclipd never empties it. `nclip delete` deletes for good at once. What nclipd deletes by itself is what is older than the days the settings say to keep, and nothing while they say forever; entries tagged `#keep` or `#pin` and the trash stay. Whether an entry goes is asked again when its turn comes, in the transaction that deletes it, for nclipd's round and for `-gc` alike: the other program is at work meanwhile, and an entry that got `#keep` or `#pin` or came back from the trash after it was picked stays. Its picture file goes once that is committed.
- **`#pin` and `#keep` are plain tags.** `#pin` puts an entry at the top of the popup's list, the most recently pinned first; the command line lists by time. `#keep` is about time alone: what nclipd deletes for its age passes over the entry, which stays where its time puts it. Neither is a lock: Del, `-gc` and `nclip delete` take such an entry like any other. A new copy of the same content takes the other tags of the earlier one, not `#pin` and not `#keep`. Memories, in the README and the manual, are these tags and nothing built for them.
- **The README is the front page, and its table is honest.** `docs/manual.md` is where everything is described; a change to what nclip does changes the manual, `/?` and `--help`, and the skill where it concerns an AI. In the README's comparison, a mark for another tool is one that was checked against that tool's own documentation or source, a cell is empty where those don't say, and macOS and Linux are "coming" until nclip runs there.
- **`#type:`, `#app:` and `#format:` are nclip's own tags.** Nobody else sets them. `#type:` and `#app:` never come off; every other tag can be taken off, `#secret` and a `#format:` included, with `nclip untag` or by deleting it from the line Shift+T opens. That line shows the entry's tags as the history has them when it opens, and Enter saves what was changed in it and nothing else: a tag the entry got meanwhile, a `#secret` from a picture just read, stays. A `#format:` tag is set only for a text that is surely that format: a missed tag costs nothing, a wrong one is noise.
- **Copying is never slowed down.** Pictures are read in a run of their own, `nclipd --read`, which the watcher starts at idle priority after a picture is stored; one picture at a time, the newest first.
- **Real dates and times everywhere**, as `2026-12-02 18:21`. No "2h ago".
- **One settings page and one notification.** The page is a view of the popup, used with the keyboard like the rest, and all it sets is in `config.json`, which a person can edit by hand; Start with Windows alone is Windows' own entry, on Plasma the file among KDE's autostart entries. Themes, sync, and anything about AIs or secrets are not settings. The notification: where Windows has no language to read pictures in, or Linux no Tesseract, nclipd says once, ever, that pictures stay private until it has. `state.json` remembers that it was said. Plasma has one more, a quiet one that goes by itself: when Enter only copied, it says so.
- **On Plasma nclip asks the desktop, and takes its no.** The hotkey is the desktop's, through the GlobalShortcuts portal: shown and changed in KDE's own settings, and `hotkey` in `config.json` is only what nclip asks for the first time. Ctrl+V is typed through the RemoteDesktop portal, after KDE's one question, with the token kept in `state.json`. A no is written down, `"paste": "copy"`, and from then on Enter copies and says so; nclip asks again only when the row Enter of the settings is switched back. The desktop's leave says nothing about where the keys go: without KWin telling which window is in front, or without a window the popup was called from, Enter copies too, and KDE is not asked. A write counts as on the clipboard when the desktop names that write's own mark, not any write of nclip. No ydotool, no uinput, nothing that needs root, and no other way around the desktop.
- **On Plasma the popup and its panel are one window.** A program can't place a window on Wayland, and two windows could not be kept beside each other. The panel is a pane of the popup's window, which grows to the side with more room by what the panel wants; the list does not move, and the rule that the panel is never over the popup holds by construction. It can't be moved by hand there. A new window is made every time the popup opens. KWin places it, with the script nclipd gives it while it runs: at the pointer when it appears, and wherever its title asks for afterwards. The same script says which window is in front, which is the window Enter pastes into and, since Wayland does not say who copied, the `#app:` of a copy.
- **On Plasma a copy outlives its program.** A selection on Wayland is gone with its owner. nclipd puts the last copy back as it was, marked so that KWin takes it only onto an empty clipboard. It puts back only what it recorded and what is no secret: never what a password manager marked, what nclip took for a secret, a copy made while it is paused or one of an ignored program. A mark that can't be read counts as one that says secret. What Klipper puts back the same way is no new copy.
- **Static programs.** `CGO_ENABLED=0`; SQLite is github.com/ncruces/go-sqlite3, which needs no C compiler. The one exception is `nclipd` for Linux: Gio's Wayland window is cgo. `nclip` for Linux stays static, and so do the tests.
- **Simple over clever.** No new dependency, package or abstraction without a need the current code cannot meet.

## Layout

| Path | What it holds |
| --- | --- |
| `cmd/nclip`, `cmd/nclipd` | the two programs; a few lines each that wire the packages together. `nclipd --read` is the run that reads the text in pictures. In `cmd/nclipd`, `daemon.go` is what the watcher does on both systems, `run_windows.go` and `run_linux.go` its windows on each |
| `internal/cli` | the nclip command: options, list, search, one entry whole, pipe, tag, untag, delete, the trash, config, recovery, restore |
| `internal/popup` | what the popup knows and does, without a window: search, selection, marks, pins, the trash, views, personas, the panel with preview or details and where its window goes, tagging, viewing a secret, the help's text, the settings page |
| `internal/ui` | the popup drawn with Gio, and its keys; it knows no window either, so its tests send keys on any system |
| `internal/store` | the history: schema, encryption, full-text index, picture files, the text read from them, a text's HTML and RTF, tags, format tags, pins, the trash, what is too old to keep, the sweep |
| `internal/query` | the search grammar, and the short words for the type tags |
| `internal/secret` | what counts as a secret, and how one is masked |
| `internal/bip39` | the key as 24 words and back |
| `internal/app` | the history's folder, config.json and how it is written, state.json, the key with DPAPI |
| `internal/platform` | everything Windows: clipboard, hotkey, tray icon, placing the popup and the panel, pasting, starting with Windows, reading text in pictures (Windows.Media.Ocr, called without cgo), DPAPI, console. Everything Plasma, in the `_linux.go` files, without cgo: the clipboard through Wayland's data-control, spoken directly; the portals for the hotkey and for typing, the tray icon and the notifications over D-Bus; the KWin script; Tesseract; the key file; the desktop file and the icons, which `nclipd --desktop` writes for `./install`. Stubs for other systems so the tests run anywhere |
| `internal/fixture`, `tools/fixture` | a made-up history of any size, for speed checks |
| `tools/shots` | draws the popup's views into PNG files without a window, to look at a layout change |
| `docs/` | the manual; the grammar and its examples; the skill for AIs |
| `build`, `install.cmd`, `install.ps1`, `install` | cross-build from any system; build and install on Windows; the guided install on Linux |

## Build and test

```sh
./build          # builds/nclip.exe and builds/nclipd.exe, version stamped
./build linux    # builds/nclip and builds/nclipd, on Linux
go vet ./... && GOOS=windows go vet ./...
go test ./...
```

`nclipd` for Linux is built with cgo and the tags `nox11,novulkan`, and needs a C compiler and the headers of Wayland, xkbcommon and EGL (`libwayland-dev libxkbcommon-dev libegl-dev`). With `CGO_ENABLED=0`, vet and the tests leave its window out and need none of that; `go vet -tags nox11,novulkan ./...` and `go test -tags nox11,novulkan ./...` take it in.

The tests run on Linux and Windows and touch no clipboard and no real history. The popup's tests send it keys without a window. What only Windows can show (the watcher, the hotkey, the tray, the popup and its panel on a real desktop, pasting, reading text in pictures, DPAPI, the console) has to be tried there, on a computer nobody is working at: the popup takes the keyboard and pasting sets the clipboard. Do that on a history of its own, never on the user's:

```
set NCLIP_HOME=C:\Temp\nclip-try
builds\nclipd.exe
builds\nclip.exe
```

`GOOS=windows go test -c -tags live -o builds/platform-live.test.exe ./internal/platform` builds the one test that pastes for real: into two windows of its own. It keeps everything the clipboard holds first, in memory, and puts it back afterwards; if something there can't be kept, it does not start. Run it on such a computer too, as `platform-live.test.exe -test.run TestLivePaste -test.v`. `TestLiveKeep` in the same program keeps the clipboard that way while you try something else there: it makes the file `NCLIP_KEEP` names once everything is kept, and puts it all back when that file is removed. `TestLiveNotify` shows nclipd's one notification from a tray icon of its own, for someone to look at.

What only Plasma can show (the watcher, KDE's two questions, the hotkey, the tray, the popup and where KWin puts it, pasting, Tesseract) has to be tried there the same way, in a Plasma 6 Wayland session, with `NCLIP_HOME`. A watcher started over ssh needs the session's `XDG_RUNTIME_DIR`, `DBUS_SESSION_BUS_ADDRESS` and `WAYLAND_DISPLAY`. `./install` is tried as a user made for it, and that user is removed afterwards.

`NCLIP_HOME` moves the whole history, key included. A watcher started this way runs beside the installed one, with a tray icon of its own; stop it when you are done (Quit in its tray menu). Only one program can have a hotkey: the watcher that starts second writes into its `nclipd.log` that the hotkey is taken, and opens its popup from its tray icon only. `go run ./tools/fixture 10000` fills an empty `NCLIP_HOME` with ten thousand entries.

The clipboard is the user's. A test that copies keeps what was there first, all of it and not only its text, does not copy if it can't, and puts it back.

`go run -tags shots,novulkan ./tools/shots temp/shots` draws the popup's views, dark and light, into PNG files. It is the one thing here that needs cgo and a graphics driver (EGL on Linux), which is why it sits behind a build tag; the programs and the tests need neither. The fonts are not Windows' own, so the pictures show the layout, not the last pixel.

Gio (gioui.org) draws the popup. On Windows it needs no C compiler; only `cmd/nclipd` imports its window package, and only in its Windows file and in its Linux file, which is built with cgo alone, so `go vet ./...` and the tests run on any system. On Wayland Gio's window is used from one goroutine only, its own; another one may ask it for a frame and nothing else.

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
